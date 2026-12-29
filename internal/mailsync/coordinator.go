package mailsync

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Options supplies the dependencies of the background sync coordinator.
// Cache and Client are providers because a window can outlive an unavailable
// cache or replace its authenticated client configuration at runtime.
type Options struct {
	Cache  func() *mailcache.Cache
	Client func() mc.Client
	Config mc.Config
	Queue  Queue
	Events func(Event)
}

// Coordinator owns one worker per configured account and publishes typed
// results. It never touches MyGo signals or windows.
type Coordinator struct {
	cache  func() *mailcache.Cache
	client func() mc.Client
	queue  Queue
	events func(Event)

	config atomic.Pointer[mc.Config]

	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	workers     map[string]*accountSyncWorker
	stopped     atomic.Bool
	wg          sync.WaitGroup
	monitorOnce sync.Once

	// policyOverride is used by deterministic callers and tests. Production
	// workers read the latest configured SyncSettings on every decision.
	policyOverride *Policy

	prefetchMu         sync.Mutex
	prefetchCancels    map[string]context.CancelFunc
	prefetchGeneration uint64
}

func New(opts Options) *Coordinator {
	cfg := opts.Config
	ctx, cancel := context.WithCancel(context.Background())
	c := &Coordinator{
		cache: opts.Cache, client: opts.Client, queue: opts.Queue, events: opts.Events,
		ctx: ctx, cancel: cancel,
		workers:         make(map[string]*accountSyncWorker),
		prefetchCancels: make(map[string]context.CancelFunc),
	}
	c.config.Store(&cfg)
	return c
}

func (c *Coordinator) configNow() *mc.Config {
	if c == nil {
		return nil
	}
	return c.config.Load()
}

func (c *Coordinator) policyNow() Policy {
	if c != nil && c.policyOverride != nil {
		return *c.policyOverride
	}
	if cfg := c.configNow(); cfg != nil {
		return PolicyFromSettings(cfg.EffectiveSync())
	}
	return DefaultPolicy()
}

// SetPolicyOverride fixes scheduling intervals for deterministic embedding or
// tests. Passing nil restores policy derived from the current configuration.
func (c *Coordinator) SetPolicyOverride(p *Policy) {
	if c == nil {
		return
	}
	c.policyOverride = p
}

func (c *Coordinator) emit(ev Event) {
	if c == nil || c.events == nil {
		return
	}
	c.events(ev)
}

// Stopped reports whether Stop has begun cancelling workers.
func (c *Coordinator) Stopped() bool {
	return c == nil || c.stopped.Load()
}

func (c *Coordinator) Stop() {
	if c == nil || c.stopped.Swap(true) {
		return
	}
	c.cancel()
	c.mu.Lock()
	workers := make([]*accountSyncWorker, 0, len(c.workers))
	for id, w := range c.workers {
		w.cancel()
		workers = append(workers, w)
		delete(c.workers, id)
	}
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *Coordinator) StartAll() {
	if c.Stopped() {
		return
	}
	c.monitorOnce.Do(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.Stopped() {
			c.wg.Go(c.monitorRecovery)
		}
	})
	cfg := c.configNow()
	if cfg == nil {
		return
	}
	for _, ac := range cfg.Accounts {
		if c.ensureWorker(ac.ID) != nil {
			c.Request(ac.ID, "INBOX", Request{})
		}
	}
}

// UpdateConfig replaces the runtime configuration, closes workers whose
// account was removed or whose server identity changed, starts newly
// configured accounts, and reapplies changed timing without rebuilding
// unaffected connections.
func (c *Coordinator) UpdateConfig(next mc.Config) {
	if c == nil || c.stopped.Load() {
		return
	}
	cp := next
	oldPtr := c.config.Swap(&cp)
	oldCfg := mc.Config{}
	if oldPtr != nil {
		oldCfg = *oldPtr
	}
	oldByID := make(map[string]account.Account, len(oldCfg.Accounts))
	for _, ac := range oldCfg.Accounts {
		oldByID[ac.ID] = ac
	}
	newByID := make(map[string]account.Account, len(next.Accounts))
	for _, ac := range next.Accounts {
		newByID[ac.ID] = ac
	}
	c.mu.Lock()
	for id, w := range c.workers {
		old, had := oldByID[id]
		nextAccount, has := newByID[id]
		if !has || !had || old.Grant != nextAccount.Grant || mailcache.Scope(old) != mailcache.Scope(nextAccount) {
			w.cancel()
			delete(c.workers, id)
		}
	}
	c.mu.Unlock()
	for _, ac := range next.Accounts {
		old, existed := oldByID[ac.ID]
		if !existed || old.Grant != ac.Grant || mailcache.Scope(old) != mailcache.Scope(ac) {
			c.mu.Lock()
			w := c.workers[ac.ID]
			c.mu.Unlock()
			if w == nil && c.ensureWorker(ac.ID) != nil {
				c.Request(ac.ID, "INBOX", Request{})
			}
		}
	}
	if oldCfg.EffectiveSync() != next.EffectiveSync() {
		c.mu.Lock()
		workers := make([]*accountSyncWorker, 0, len(c.workers))
		for _, w := range c.workers {
			workers = append(workers, w)
		}
		c.mu.Unlock()
		for _, w := range workers {
			w.applyPolicyChange()
		}
	}
}

func (c *Coordinator) ensureWorker(accountID string) *accountSyncWorker {
	if c == nil || accountID == "" || c.stopped.Load() {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Stopped() {
		return nil
	}
	if w := c.workers[accountID]; w != nil {
		return w
	}
	cfg := c.configNow()
	if cfg == nil {
		return nil
	}
	if _, ok := accountByID(cfg.Accounts, accountID); !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(c.ctx)
	w := &accountSyncWorker{
		coord: c, accountID: accountID, ctx: ctx, cancel: cancel,
		wake:     make(chan struct{}, 1),
		requests: make(map[string]Request),
		watched:  make(map[string]bool),
		loaded:   make(map[string]int),
		states:   make(map[string]*folderSyncState),
		access:   make(map[string]uint64),
	}
	c.workers[accountID] = w
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		w.run()
	}()
	return w
}

// SetSelected records which folder is currently visible for an account. The
// previous folder is downgraded immediately to its low-frequency role, and
// other accounts are explicitly cleared when the UI switches accounts.
func (c *Coordinator) SetSelected(accountID, folder string) {
	if c == nil || accountID == "" || c.stopped.Load() {
		return
	}
	c.mu.Lock()
	w := c.workers[accountID]
	c.mu.Unlock()
	if w == nil {
		if folder == "" {
			return
		}
		w = c.ensureWorker(accountID)
	}
	if w != nil {
		w.setSelected(folder)
	}
}

func (c *Coordinator) Request(accountID, folder string, req Request) {
	if c == nil || folder == "" || c.stopped.Load() {
		return
	}
	w := c.ensureWorker(accountID)
	if w == nil {
		return
	}
	w.addRequest(folder, req)
}

// InitialSyncPending distinguishes a first load from a cache hit or a
// background refresh. Requests skipped for freshness or backoff have no
// completion event for the UI to wait for.
func (c *Coordinator) InitialSyncPending(accountID, folder string) bool {
	if c.Stopped() {
		return false
	}
	c.mu.Lock()
	w := c.workers[accountID]
	c.mu.Unlock()
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, queued := w.requests[folder]
	st := w.states[folder]
	return (queued || w.inflight == folder) && (st == nil || st.lastSuccess.IsZero() && st.lastError == nil)
}

func (c *Coordinator) StopPrefetch() {
	if c == nil {
		return
	}
	c.prefetchMu.Lock()
	c.prefetchGeneration++
	for key, cancel := range c.prefetchCancels {
		cancel()
		delete(c.prefetchCancels, key)
	}
	c.prefetchMu.Unlock()
}

// ActivePrefetches reports how many background body batches are registered.
func (c *Coordinator) ActivePrefetches() int {
	if c == nil {
		return 0
	}
	c.prefetchMu.Lock()
	defer c.prefetchMu.Unlock()
	return len(c.prefetchCancels)
}

func (c *Coordinator) prefetchEpoch() uint64 {
	c.prefetchMu.Lock()
	defer c.prefetchMu.Unlock()
	return c.prefetchGeneration
}

func (c *Coordinator) beginPrefetch(key string, cancel context.CancelFunc, epoch uint64) bool {
	c.prefetchMu.Lock()
	defer c.prefetchMu.Unlock()
	if epoch != c.prefetchGeneration {
		return false
	}
	if c.prefetchCancels == nil {
		c.prefetchCancels = make(map[string]context.CancelFunc)
	}
	c.prefetchCancels[key] = cancel
	return true
}

func (c *Coordinator) endPrefetch(key string) {
	c.prefetchMu.Lock()
	delete(c.prefetchCancels, key)
	c.prefetchMu.Unlock()
}

// Request describes a folder sync request. Higher priority values win; the
// worker fills in sequence order when it queues the request.
type Request struct {
	Force         bool
	FoldersForce  bool
	More          bool
	Offset        int
	Keep          int
	Priority      int
	RefreshID     uint64 // Returned with the completion event for a manual refresh.
	reconnect     bool
	enteringInbox bool
	seq           uint64
}

func accountByID(accounts []account.Account, id string) (account.Account, bool) {
	for _, ac := range accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return account.Account{}, false
}
