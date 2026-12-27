package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// syncPolicy keeps background timing explicit and testable. Folder message
// freshness and folder-list metadata freshness are deliberately separate.
type syncPolicy struct {
	InboxIdleSafety time.Duration
	InboxPoll       time.Duration
	SelectedFolder  time.Duration
	OtherFolder     time.Duration
	FolderListFresh time.Duration
	JobTimeout      time.Duration
	BackoffBase     time.Duration
	BackoffMax      time.Duration
	IdleWait        time.Duration
}

func defaultSyncPolicy() syncPolicy {
	return syncPolicyFromSettings(mc.DefaultSyncSettings())
}

func syncPolicyFromSettings(settings mc.SyncSettings) syncPolicy {
	return syncPolicy{
		InboxIdleSafety: time.Duration(settings.InboxIdleSafetySeconds) * time.Second,
		InboxPoll:       time.Duration(settings.InboxPollSeconds) * time.Second,
		SelectedFolder:  time.Duration(settings.SelectedFolderSeconds) * time.Second,
		OtherFolder:     time.Duration(settings.OtherFolderSeconds) * time.Second,
		FolderListFresh: time.Duration(settings.FolderListSeconds) * time.Second,
		JobTimeout:      time.Duration(settings.JobTimeoutSeconds) * time.Second,
		BackoffBase:     time.Duration(settings.BackoffBaseSeconds) * time.Second,
		BackoffMax:      time.Duration(settings.BackoffMaxSeconds) * time.Second,
		IdleWait:        time.Duration(settings.IdleWaitSeconds) * time.Second,
	}
}

type syncCoordinator struct {
	app     *app
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	workers map[string]*accountSyncWorker
	stopped atomic.Bool
	wg      sync.WaitGroup
	// policyOverride is used by deterministic tests. Production workers read
	// the latest persisted settings from queueCfg on every decision.
	policyOverride *syncPolicy
}

func newSyncCoordinator(a *app) *syncCoordinator {
	ctx, cancel := context.WithCancel(context.Background())
	return &syncCoordinator{
		app: a, ctx: ctx, cancel: cancel,
		workers: make(map[string]*accountSyncWorker),
	}
}

func (c *syncCoordinator) policyNow() syncPolicy {
	if c != nil && c.policyOverride != nil {
		return *c.policyOverride
	}
	if c != nil && c.app != nil {
		if cfg := c.app.queueCfg.Load(); cfg != nil {
			return syncPolicyFromSettings(cfg.EffectiveSync())
		}
	}
	return defaultSyncPolicy()
}

func (c *syncCoordinator) stop() {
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

func (c *syncCoordinator) startAll() {
	if c == nil || c.stopped.Load() {
		return
	}
	cfg := c.app.queueCfg.Load()
	if cfg == nil {
		return
	}
	for _, ac := range cfg.Accounts {
		if c.ensureWorker(ac.ID) != nil {
			c.request(ac.ID, "INBOX", folderSyncRequest{})
		}
	}
}

// configChanged closes workers whose account was removed or whose server
// identity changed, and starts newly configured accounts. Queries already in
// flight are additionally checked against the UI's current account scope.
func (c *syncCoordinator) configChanged(oldCfg, newCfg mc.Config) {
	if c == nil || c.stopped.Load() {
		return
	}
	oldByID := make(map[string]mc.Account, len(oldCfg.Accounts))
	for _, ac := range oldCfg.Accounts {
		oldByID[ac.ID] = ac
	}
	newByID := make(map[string]mc.Account, len(newCfg.Accounts))
	for _, ac := range newCfg.Accounts {
		newByID[ac.ID] = ac
	}
	c.mu.Lock()
	for id, w := range c.workers {
		old, had := oldByID[id]
		next, has := newByID[id]
		if !has || !had || mailcache.Scope(old) != mailcache.Scope(next) {
			w.cancel()
			delete(c.workers, id)
		}
	}
	c.mu.Unlock()
	for _, ac := range newCfg.Accounts {
		old, existed := oldByID[ac.ID]
		if !existed || mailcache.Scope(old) != mailcache.Scope(ac) {
			c.mu.Lock()
			w := c.workers[ac.ID]
			c.mu.Unlock()
			if w == nil && c.ensureWorker(ac.ID) != nil {
				c.request(ac.ID, "INBOX", folderSyncRequest{})
			}
		}
	}
	if oldCfg.EffectiveSync() != newCfg.EffectiveSync() {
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

func (c *syncCoordinator) ensureWorker(accountID string) *accountSyncWorker {
	if c == nil || accountID == "" || c.stopped.Load() {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if w := c.workers[accountID]; w != nil {
		return w
	}
	cfg := c.app.queueCfg.Load()
	if cfg == nil {
		return nil
	}
	if _, ok := accountByID(cfg.Accounts, accountID); !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(c.ctx)
	w := &accountSyncWorker{
		app: c.app, accountID: accountID, ctx: ctx, cancel: cancel,
		wake:     make(chan struct{}, 1),
		requests: make(map[string]folderSyncRequest),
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

// setSelected records which folder is currently visible for an account. The
// previous folder is downgraded immediately to its low-frequency role, and
// other accounts are explicitly cleared when the UI switches accounts.
func (c *syncCoordinator) setSelected(accountID, folder string) {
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

func (c *syncCoordinator) request(accountID, folder string, req folderSyncRequest) {
	if c == nil || folder == "" || c.stopped.Load() {
		return
	}
	w := c.ensureWorker(accountID)
	if w == nil {
		return
	}
	w.addRequest(folder, req)
}

type folderSyncRequest struct {
	force        bool
	foldersForce bool
	more         bool
	offset       int
	keep         int
	seq          uint64
	priority     int
}

type folderSyncState struct {
	lastAttempt time.Time
	lastSuccess time.Time
	lastError   error
	failures    int
	nextAttempt time.Time
}

type accountSyncWorker struct {
	app       *app
	accountID string
	ctx       context.Context
	cancel    context.CancelFunc
	wake      chan struct{}

	mu       sync.Mutex
	nextSeq  uint64
	access   map[string]uint64
	accessID uint64
	requests map[string]folderSyncRequest
	watched  map[string]bool
	loaded   map[string]int
	states   map[string]*folderSyncState
	inflight string
	selected string
	wakeAt   time.Time

	session           *mc.Session
	foldersAt         time.Time
	foldersFailedAt   time.Time
	foldersNext       time.Time
	foldersErr        error
	foldersFailures   int
	idleRejected      atomic.Bool
	idleUsable        atomic.Bool
	prefetchQueue     []prefetchTask
	prefetchSeq       uint64
	prefetchCancel    context.CancelFunc
	prefetchActiveKey string
}

type prefetchTask struct {
	folder string
	items  []mc.Summary
	seq    uint64
}

const (
	maxTrackedFolders = 12
)

func (w *accountSyncWorker) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *accountSyncWorker) policyNow() syncPolicy {
	if w != nil && w.app != nil && w.app.syncs != nil {
		return w.app.syncs.policyNow()
	}
	return defaultSyncPolicy()
}

func (w *accountSyncWorker) intervalForLocked(folder string, p syncPolicy) time.Duration {
	if folder == w.selected {
		return p.SelectedFolder
	}
	if folder == "INBOX" {
		if w.idleUsable.Load() {
			return p.InboxIdleSafety
		}
		return p.InboxPoll
	}
	return p.OtherFolder
}

func (w *accountSyncWorker) trackLocked(folder string) {
	if folder == "" {
		return
	}
	w.watched[folder] = true
	w.accessID++
	w.access[folder] = w.accessID
	for len(w.watched) > maxTrackedFolders {
		victim := ""
		var oldest uint64
		for candidate := range w.watched {
			if candidate == "INBOX" || candidate == w.selected || candidate == w.inflight {
				continue
			}
			if _, pending := w.requests[candidate]; pending {
				continue
			}
			if victim == "" || w.access[candidate] < oldest {
				victim, oldest = candidate, w.access[candidate]
			}
		}
		if victim == "" {
			break
		}
		delete(w.watched, victim)
		delete(w.access, victim)
	}
}

func (w *accountSyncWorker) setSelected(folder string) {
	p := w.policyNow()
	now := time.Now()
	w.mu.Lock()
	if w.selected == folder {
		w.mu.Unlock()
		return
	}
	oldSelected := w.selected
	w.selected = folder
	if folder != "" {
		w.trackLocked(folder)
	}
	wakeAt := w.wakeAt
	w.mu.Unlock()
	// A newly selected folder becomes high-frequency immediately. If it is
	// stale under the selected role, addRequest queues one pass; if it is
	// still fresh, no IMAP wake is generated for rapid cached switches.
	if folder != "" {
		w.addRequest(folder, folderSyncRequest{priority: 2})
	}
	w.mu.Lock()
	p = w.policyNow()
	shouldWake := false
	for _, candidate := range []string{folder, oldSelected} {
		if candidate == "" {
			continue
		}
		interval := w.intervalForLocked(candidate, p)
		due := folderDue(w.states[candidate], now, interval)
		threshold := time.Second
		if interval/4 < threshold {
			threshold = interval / 4
		}
		if !due.After(now) {
			shouldWake = true
		} else if !wakeAt.IsZero() && due.Before(wakeAt) && wakeAt.Sub(due) > threshold {
			shouldWake = true
		}
	}
	w.mu.Unlock()
	if shouldWake {
		w.signal()
	}
}

func (w *accountSyncWorker) applyPolicyChange() {
	p := w.policyNow()
	w.mu.Lock()
	for _, st := range w.states {
		if st.lastError != nil && !st.lastAttempt.IsZero() {
			st.nextAttempt = st.lastAttempt.Add(backoffDuration(p, st.failures))
		}
	}
	if w.foldersErr != nil && !w.foldersFailedAt.IsZero() {
		w.foldersNext = w.foldersFailedAt.Add(backoffDuration(p, w.foldersFailures))
	}
	w.mu.Unlock()
	// Wake an IDLE wait once so it recomputes the next due time with the new
	// settings. The session and pending requests remain intact.
	w.signal()
}

func (w *accountSyncWorker) addRequest(folder string, req folderSyncRequest) {
	p := w.policyNow()
	w.mu.Lock()
	w.trackLocked(folder)
	if req.keep > w.loaded[folder] {
		w.loaded[folder] = req.keep
	}
	if !req.force && !req.more {
		if st := w.states[folder]; st != nil {
			now := time.Now()
			if st.lastError == nil && !st.lastSuccess.IsZero() && now.Before(st.lastSuccess.Add(w.intervalForLocked(folder, p))) {
				w.mu.Unlock()
				return
			}
			if st.lastError != nil && now.Before(st.nextAttempt) {
				w.mu.Unlock()
				return
			}
		}
	}
	if old, ok := w.requests[folder]; ok {
		old.force = old.force || req.force
		old.foldersForce = old.foldersForce || req.foldersForce
		if req.more {
			old.more = true
			old.offset = req.offset
		}
		if req.keep > old.keep {
			old.keep = req.keep
		}
		if req.priority > old.priority {
			old.priority = req.priority
		}
		w.requests[folder] = old
	} else if w.inflight == folder && !req.force && !req.more {
		// The pass already running for this folder will leave it fresh.
		w.mu.Unlock()
		return
	} else {
		w.nextSeq++
		req.seq = w.nextSeq
		w.requests[folder] = req
	}
	if w.prefetchCancel != nil {
		// Yield a background body batch to a real folder request.
		w.prefetchCancel()
	}
	w.mu.Unlock()
	w.signal()
}

func (w *accountSyncWorker) currentAccount() (mc.Account, bool) {
	cfg := w.app.queueCfg.Load()
	if cfg == nil {
		return mc.Account{}, false
	}
	return accountByID(cfg.Accounts, w.accountID)
}

func (w *accountSyncWorker) run() {
	defer w.dropSession()
	for {
		if w.ctx.Err() != nil {
			return
		}
		if _, ok := w.currentAccount(); !ok {
			return
		}
		now := time.Now()
		if task, ok := w.nextTask(now); ok {
			w.clearWakeAt()
			w.executeTask(task)
			continue
		}
		wait := w.nextWait(now)
		if wait <= 0 {
			wait = time.Millisecond
		}
		w.mu.Lock()
		w.wakeAt = now.Add(wait)
		w.mu.Unlock()
		if w.canIdle() {
			w.waitIdle(wait)
			w.clearWakeAt()
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-w.ctx.Done():
			timer.Stop()
			return
		case <-w.wake:
			timer.Stop()
		case <-timer.C:
		}
		w.clearWakeAt()
	}
}

type syncTaskKind int

const (
	taskFolder syncTaskKind = iota
	taskFolderList
	taskPrefetch
)

type syncTask struct {
	kind   syncTaskKind
	folder string
	req    folderSyncRequest
	items  []mc.Summary
}

func (w *accountSyncWorker) clearWakeAt() {
	w.mu.Lock()
	w.wakeAt = time.Time{}
	w.mu.Unlock()
}

func (w *accountSyncWorker) nextTask(now time.Time) (syncTask, bool) {
	if folder, req, ok := w.takeRequest(); ok {
		return syncTask{kind: taskFolder, folder: folder, req: req}, true
	}
	dueFolder, dueAt, req, hasFolder := w.takeDueFolder(now)
	dueList, listAt := w.folderListDue(now)
	if dueList && (!hasFolder || !listAt.After(dueAt)) {
		if hasFolder {
			w.clearInflight(dueFolder)
		}
		return syncTask{kind: taskFolderList}, true
	}
	if hasFolder {
		return syncTask{kind: taskFolder, folder: dueFolder, req: req}, true
	}
	if folder, items, ok := w.takePrefetch(); ok {
		return syncTask{kind: taskPrefetch, folder: folder, items: items}, true
	}
	return syncTask{}, false
}

func (w *accountSyncWorker) takeRequest() (string, folderSyncRequest, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var chosen string
	var req folderSyncRequest
	found := false
	for folder, r := range w.requests {
		if !found || r.priority > req.priority || (r.priority == req.priority && r.seq < req.seq) {
			chosen, req, found = folder, r, true
		}
	}
	if found {
		delete(w.requests, chosen)
		w.inflight = chosen
		if req.keep < w.loaded[chosen] {
			req.keep = w.loaded[chosen]
		}
		return chosen, req, true
	}
	return "", folderSyncRequest{}, false
}

func (w *accountSyncWorker) takeDueFolder(now time.Time) (string, time.Time, folderSyncRequest, bool) {
	p := w.policyNow()
	w.mu.Lock()
	defer w.mu.Unlock()
	var chosen string
	var dueAt time.Time
	var req folderSyncRequest
	found := false
	for folder := range w.watched {
		st := w.states[folder]
		due := folderDue(st, now, w.intervalForLocked(folder, p))
		if due.After(now) {
			continue
		}
		if !found || due.Before(dueAt) || (due.Equal(dueAt) && folderPriority(folder, w.selected) < folderPriority(chosen, w.selected)) ||
			(due.Equal(dueAt) && folderPriority(folder, w.selected) == folderPriority(chosen, w.selected) && folder < chosen) {
			chosen, dueAt, found = folder, due, true
			req = folderSyncRequest{keep: w.loaded[folder]}
			if st != nil && st.lastError != nil {
				// Retry after backoff bypasses the freshness gate.
				req.force = true
			}
		}
	}
	if found {
		w.inflight = chosen
		return chosen, dueAt, req, true
	}
	return "", time.Time{}, folderSyncRequest{}, false
}

func folderPriority(folder, selected string) int {
	if folder == "INBOX" {
		return 0
	}
	if folder == selected {
		return 1
	}
	return 2
}

func folderDue(st *folderSyncState, now time.Time, fresh time.Duration) time.Time {
	if st == nil {
		return now
	}
	if st.lastError != nil {
		if st.nextAttempt.IsZero() {
			return now
		}
		return st.nextAttempt
	}
	if st.lastSuccess.IsZero() {
		return now
	}
	return st.lastSuccess.Add(fresh)
}

func (w *accountSyncWorker) clearInflight(folder string) {
	w.mu.Lock()
	if w.inflight == folder {
		w.inflight = ""
	}
	w.mu.Unlock()
}

func (w *accountSyncWorker) setLoaded(folder string, n int) {
	w.mu.Lock()
	w.loaded[folder] = n
	w.mu.Unlock()
}

func (w *accountSyncWorker) loadedCount(folder string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.loaded[folder]
}

func (w *accountSyncWorker) recordFailure(folder string, err error, now time.Time) {
	p := w.policyNow()
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.states[folder]
	if st == nil {
		st = &folderSyncState{}
		w.states[folder] = st
	}
	st.lastAttempt = now
	st.lastError = err
	st.failures++
	st.nextAttempt = now.Add(backoffDuration(p, st.failures))
}

func (w *accountSyncWorker) recordSuccess(folder string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.states[folder]
	if st == nil {
		st = &folderSyncState{}
		w.states[folder] = st
	}
	st.lastAttempt = now
	st.lastSuccess = now
	st.lastError = nil
	st.failures = 0
	st.nextAttempt = time.Time{}
}

func (w *accountSyncWorker) backoff(failures int) time.Duration {
	return backoffDuration(w.policyNow(), failures)
}

func backoffDuration(p syncPolicy, failures int) time.Duration {
	delay := p.BackoffBase
	if delay <= 0 {
		delay = time.Second
	}
	for i := 1; i < failures; i++ {
		delay *= 2
		if p.BackoffMax > 0 && delay >= p.BackoffMax {
			break
		}
	}
	if p.BackoffMax > 0 && delay > p.BackoffMax {
		delay = p.BackoffMax
	}
	return delay
}

func (w *accountSyncWorker) folderListDue(now time.Time) (bool, time.Time) {
	if w.foldersErr != nil {
		if w.foldersNext.IsZero() || !now.Before(w.foldersNext) {
			return true, now
		}
		return false, w.foldersNext
	}
	if w.foldersAt.IsZero() {
		return true, now
	}
	next := w.foldersAt.Add(w.policyNow().FolderListFresh)
	return !now.Before(next), next
}

func (w *accountSyncWorker) nextWait(now time.Time) time.Duration {
	var earliest time.Time
	consider := func(t time.Time) {
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	p := w.policyNow()
	w.mu.Lock()
	if len(w.requests) > 0 {
		w.mu.Unlock()
		return time.Millisecond
	}
	for folder := range w.watched {
		consider(folderDue(w.states[folder], now, w.intervalForLocked(folder, p)))
	}
	w.mu.Unlock()
	if due, next := w.folderListDue(now); due {
		consider(now)
	} else {
		consider(next)
	}
	if earliest.IsZero() {
		if p.SelectedFolder > 0 {
			return p.SelectedFolder
		}
		return time.Minute
	}
	if !earliest.After(now) {
		return time.Millisecond
	}
	return earliest.Sub(now)
}

func (w *accountSyncWorker) newSession(ac mc.Account) error {
	session, err := w.app.client.NewSession(w.ctx, ac)
	if err != nil {
		return err
	}
	w.session = session
	w.idleUsable.Store(session.SupportsIdle() && !w.idleRejected.Load())
	return nil
}

func (w *accountSyncWorker) dropSession() {
	if w.session != nil {
		_ = w.session.Close()
		w.session = nil
	}
	w.idleUsable.Store(false)
}

type localCacheError struct{ err error }

func (e *localCacheError) Error() string { return e.err.Error() }
func (e *localCacheError) Unwrap() error { return e.err }

func cacheError(err error) error {
	if err == nil {
		return nil
	}
	var local *localCacheError
	if errors.As(err, &local) {
		return err
	}
	return &localCacheError{err}
}

func isCacheError(err error) bool {
	var local *localCacheError
	return errors.As(err, &local)
}

type folderUpdate struct {
	account mc.Account
	folder  string
	items   []mc.Summary
	more    bool
}

func (w *accountSyncWorker) executeTask(task syncTask) {
	switch task.kind {
	case taskFolder:
		w.execute(task.folder, task.req)
	case taskFolderList:
		w.refreshFoldersOnly()
	case taskPrefetch:
		w.runPrefetchTask(task.folder, task.items)
	}
}

func (w *accountSyncWorker) execute(folder string, req folderSyncRequest) {
	defer w.clearInflight(folder)
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	p := w.policyNow()
	now := time.Now()
	if !req.more && !req.force {
		w.mu.Lock()
		st := w.states[folder]
		skip := false
		if st != nil {
			if st.lastError == nil && !st.lastSuccess.IsZero() && now.Before(st.lastSuccess.Add(w.intervalForLocked(folder, p))) {
				skip = true
			}
			if st.lastError != nil && now.Before(st.nextAttempt) {
				skip = true
			}
		}
		w.mu.Unlock()
		if skip {
			return
		}
	}
	jobCtx, cancel := context.WithTimeout(w.ctx, p.JobTimeout)
	defer cancel()
	if w.session == nil {
		if err := w.newSession(ac); err != nil {
			at := time.Now()
			w.recordFailure(folder, err, at)
			foldersDue, _ := w.folderListDue(at)
			if req.foldersForce || foldersDue {
				w.recordFoldersFailure(err, at)
				w.postFoldersFailure(ac, err)
			}
			w.postFailure(ac, folder, err, nil)
			return
		}
	}
	var folderListErr error
	if due, _ := w.folderListDue(now); req.foldersForce || due {
		folderListErr = w.refreshFolders(jobCtx, ac)
	}
	w.mu.Lock()
	selected := w.selected
	w.mu.Unlock()
	if !req.more && !req.force && folder != "INBOX" && folder != selected {
		skip, err := w.probeOtherFolder(jobCtx, ac, folder)
		if err == nil && skip {
			// STATUS proved UIDVALIDITY, UIDNEXT and HIGHESTMODSEQ are
			// unchanged for this non-selected folder. No EXAMINE is needed.
			w.recordSuccess(folder, time.Now())
			return
		}
		// A status error or any difference falls through to the normal
		// EXAMINE-based incremental/full reconciliation.
	}
	update, err := w.syncFolder(jobCtx, ac, folder, req)
	at := time.Now()
	if err != nil {
		if jobCtx.Err() != nil || !isCacheError(err) {
			w.dropSession()
		}
		w.recordFailure(folder, err, at)
		w.postFailure(ac, folder, err, folderListErr)
		return
	}
	w.recordSuccess(folder, at)
	w.setLoaded(folder, len(update.items))
	w.postSuccess(update, folderListErr)
	if !req.more {
		w.enqueuePrefetch(ac, folder, update.items)
	}
}

// probeOtherFolder cheaply verifies a non-selected, non-INBOX folder. It
// returns (true, nil) only when a reliable UIDVALIDITY+UIDNEXT+HIGHESTMODSEQ
// baseline and matching STATUS prove that no message state changed. Any
// missing CONDSTORE/NOMODSEQ/error returns false so the caller reconciles
// flags reliably with EXAMINE instead of trusting MESSAGES/UNSEEN counts.
func (w *accountSyncWorker) probeOtherFolder(ctx context.Context, ac mc.Account, folder string) (bool, error) {
	if w.app.disk == nil || w.session == nil || !w.session.SupportsCondStore() {
		return false, nil
	}
	state, ok, err := w.app.disk.State(ctx, ac, folder)
	if err != nil {
		return false, cacheError(err)
	}
	if !ok || state.Validity == 0 || state.UIDNext == 0 || state.HighestModSeq == 0 {
		return false, nil
	}
	var status mc.FolderStatus
	status, err = w.session.Status(ctx, folder)
	if err != nil {
		// Never treat a failed probe as "unchanged". Fall back to the
		// complete EXAMINE path below.
		return false, nil
	}
	if status.Validity == 0 || status.UIDNext == 0 || status.HighestModSeq == 0 {
		return false, nil
	}
	unchanged := status.Validity == state.Validity &&
		status.UIDNext == state.UIDNext &&
		status.HighestModSeq == state.HighestModSeq
	return unchanged, nil
}

func (w *accountSyncWorker) refreshFolders(ctx context.Context, ac mc.Account) error {
	folders, statuses, combined, err := w.session.FoldersWithStatus(ctx)
	now := time.Now()
	if err != nil {
		w.recordFoldersFailure(err, now)
		w.postFoldersFailure(ac, err)
		return err
	}
	w.foldersAt = now
	w.foldersFailedAt = time.Time{}
	w.foldersNext = time.Time{}
	w.foldersErr = nil
	w.foldersFailures = 0
	if combined {
		w.reconcileFolderStatuses(ctx, ac, statuses, now)
	}
	w.postFolders(ac, folders)
	if w.app.disk != nil {
		if err = w.app.disk.SaveFolders(ctx, ac, folders); err != nil {
			return cacheError(err)
		}
	}
	return nil
}

// reconcileFolderStatuses consumes LIST-STATUS metadata immediately at the
// probe timestamp. Unchanged folders are marked verified; any change, missing
// CONDSTORE/NOMODSEQ baseline or incomplete status queues a safe EXAMINE pass.
// Selected folders, INBOX and the currently executing folder are excluded.
func (w *accountSyncWorker) reconcileFolderStatuses(ctx context.Context, ac mc.Account, statuses map[string]mc.FolderStatus, now time.Time) {
	if len(statuses) == 0 || w.app.disk == nil {
		return
	}
	w.mu.Lock()
	selected := w.selected
	inflight := w.inflight
	var folders []string
	for folder := range w.watched {
		if folder == "INBOX" || folder == selected || folder == inflight {
			continue
		}
		if _, ok := statuses[folder]; ok {
			folders = append(folders, folder)
		}
	}
	w.mu.Unlock()
	for _, folder := range folders {
		status := statuses[folder]
		state, ok, err := w.app.disk.State(ctx, ac, folder)
		if err != nil {
			continue
		}
		reliable := ok && state.Validity != 0 && state.UIDNext != 0 && state.HighestModSeq != 0 &&
			status.Validity != 0 && status.UIDNext != 0 && status.HighestModSeq != 0
		if !reliable {
			// Without CONDSTORE/NOMODSEQ or a complete baseline, LIST-STATUS
			// counts cannot prove flags unchanged. Leave the folder to its
			// own low-frequency EXAMINE/UID-FLAGS reconciliation deadline.
			continue
		}
		if status.Validity == state.Validity &&
			status.UIDNext == state.UIDNext && status.HighestModSeq == state.HighestModSeq {
			w.recordSuccess(folder, now)
			continue
		}
		// A reliable baseline plus a reliable differing status is actionable
		// immediately, within the low-frequency folder role.
		w.addRequest(folder, folderSyncRequest{force: true, priority: 1})
	}
}

func (w *accountSyncWorker) refreshFoldersOnly() {
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	jobCtx, cancel := context.WithTimeout(w.ctx, w.policyNow().JobTimeout)
	defer cancel()
	if w.session == nil {
		if err := w.newSession(ac); err != nil {
			at := time.Now()
			w.recordFoldersFailure(err, at)
			w.postFoldersFailure(ac, err)
			return
		}
	}
	if err := w.refreshFolders(jobCtx, ac); err != nil && !isCacheError(err) {
		w.dropSession()
	}
}

func (w *accountSyncWorker) recordFoldersFailure(err error, now time.Time) {
	w.foldersFailures++
	w.foldersErr = err
	w.foldersFailedAt = now
	w.foldersNext = now.Add(backoffDuration(w.policyNow(), w.foldersFailures))
}

func (w *accountSyncWorker) syncFolder(ctx context.Context, ac mc.Account, folder string, req folderSyncRequest) (folderUpdate, error) {
	update := folderUpdate{account: ac, folder: folder}
	w.app.queueMu.Lock()
	defer w.app.queueMu.Unlock()
	if w.app.disk == nil {
		if req.more {
			return update, cacheError(errors.New("本地缓存不可用"))
		}
		page, err := w.session.ListPage(ctx, folder, 0, 100)
		if err != nil {
			return update, err
		}
		update.items, update.more = page.Items, page.More
		return update, nil
	}
	flushed := w.app.flushQueueLocked(ctx)
	if ctx.Err() != nil {
		return update, ctx.Err()
	}
	if flushed.err != nil && (flushed.accountID == "" || flushed.accountID == ac.ID) {
		return update, cacheError(fmt.Errorf("待同步操作未完成 · %w", flushed.err))
	}
	disk := w.app.disk
	if req.more {
		offset := req.offset
		if offset < 0 {
			offset = 0
		}
		page, err := w.session.ListPage(ctx, folder, uint32(offset), 100)
		if err != nil {
			return update, err
		}
		if err = disk.StorePage(ctx, ac, folder, mailcache.Page{Items: page.Items, More: page.More}, false); err != nil {
			return update, cacheError(err)
		}
		if err = disk.ReapplyQueue(ctx, ac); err != nil {
			return update, cacheError(err)
		}
		limit := max(100, offset+len(page.Items))
		loaded, err := disk.Load(ctx, ac, folder, 0, limit)
		if err != nil {
			return update, cacheError(err)
		}
		update.items, update.more = loaded.Items, loaded.More
		return update, nil
	}
	state, ok, err := disk.State(ctx, ac, folder)
	if err != nil {
		return update, cacheError(err)
	}
	if !ok {
		page, err := w.session.ListPage(ctx, folder, 0, 100)
		if err != nil {
			return update, err
		}
		p := mailcache.Page{
			Items: page.Items, More: page.More,
			Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
		}
		if err = disk.StorePage(ctx, ac, folder, p, true); err != nil {
			return update, cacheError(err)
		}
	} else {
		changes, err := w.session.Sync(ctx, folder, state, 100)
		if err != nil {
			return update, err
		}
		if changes.Full {
			page := changes.FullPage
			if page == nil {
				loaded, listErr := w.session.ListPage(ctx, folder, 0, 100)
				if listErr != nil {
					return update, listErr
				}
				page = &loaded
			}
			p := mailcache.Page{
				Items: page.Items, More: page.More,
				Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
			}
			if err = disk.StorePage(ctx, ac, folder, p, true); err != nil {
				return update, cacheError(err)
			}
		} else if err = disk.ApplySync(ctx, ac, folder, changes); err != nil {
			return update, cacheError(err)
		}
		// A successful incremental result has now atomically advanced the
		// folder baseline together with every flag/UID change above.
	}
	if err = disk.ReapplyQueue(ctx, ac); err != nil {
		return update, cacheError(err)
	}
	limit := max(100, w.loadedCount(folder), req.keep)
	loaded, err := disk.Load(ctx, ac, folder, 0, limit)
	if err != nil {
		return update, cacheError(err)
	}
	update.items, update.more = loaded.Items, loaded.More
	return update, nil
}

func (w *accountSyncWorker) waitIdle(wait time.Duration) {
	p := w.policyNow()
	if wait > p.IdleWait {
		wait = p.IdleWait
	}
	if w.session.Selected() != "INBOX" {
		selectCtx, cancel := context.WithTimeout(w.ctx, p.JobTimeout)
		err := w.session.SelectReadOnly(selectCtx, "INBOX")
		cancel()
		if err != nil {
			w.handleIdleError(err)
			return
		}
	}
	event, err := w.session.Idle(w.ctx, w.wake, wait)
	if err != nil {
		w.handleIdleError(err)
		return
	}
	w.idleUsable.Store(true)
	if event {
		w.addRequest("INBOX", folderSyncRequest{force: true, priority: 3})
	}
}

func (w *accountSyncWorker) canIdle() bool {
	p := w.policyNow()
	if w.session == nil || w.idleRejected.Load() || !w.idleUsable.Load() || p.IdleWait <= 0 || !w.session.SupportsIdle() {
		return false
	}
	w.mu.Lock()
	watching := w.watched["INBOX"]
	w.mu.Unlock()
	return watching
}

func (w *accountSyncWorker) handleIdleError(err error) {
	if w.ctx.Err() != nil {
		return
	}
	if errors.Is(err, mc.ErrIdleUnsupported) {
		w.idleRejected.Store(true)
		w.idleUsable.Store(false)
		return
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		// A server that advertises IDLE but rejects it falls back to polling.
		w.idleRejected.Store(true)
		w.idleUsable.Store(false)
		return
	}
	w.idleUsable.Store(false)
	w.dropSession()
	w.recordFailure("INBOX", err, time.Now())
}

func (w *accountSyncWorker) postFolders(ac mc.Account, folders []mc.Folder) {
	w.app.postUI(func() {
		current, ok := w.app.configAccountUI(ac.ID)
		if !ok || mailcache.Scope(current) != mailcache.Scope(ac) {
			return
		}
		w.app.applyFolders(current, folders)
	})
}

func (w *accountSyncWorker) postFoldersFailure(ac mc.Account, err error) {
	if err == nil {
		return
	}
	w.app.postUI(func() {
		current, ok := w.app.configAccountUI(ac.ID)
		if !ok || mailcache.Scope(current) != mailcache.Scope(ac) {
			return
		}
		if w.app.box.Peek().Account.ID == ac.ID {
			w.app.syncFailed.Set(true)
			w.app.status.Set("文件夹列表刷新失败 · " + err.Error())
		}
	})
}

func (w *accountSyncWorker) postSuccess(update folderUpdate, folderListErr error) {
	w.app.postUI(func() {
		current, ok := w.app.configAccountUI(update.account.ID)
		if !ok || mailcache.Scope(current) != mailcache.Scope(update.account) {
			return
		}
		snapshot := &mailbox{
			Account: current, Folder: update.folder,
			Folders: w.app.directories[current.ID],
			Items:   update.items, More: update.more,
		}
		box := w.app.box.Peek()
		if box.Account.ID == current.ID && box.Folder == update.folder {
			next := *box
			next.Account = current
			if snapshot.Folders != nil {
				next.Folders = snapshot.Folders
			}
			next.Items = update.items
			next.More = update.more
			w.app.publish(&next)
			if folderListErr != nil {
				w.app.syncFailed.Set(true)
				w.app.status.Set("同步完成，" + folderListFailureText(folderListErr))
			} else {
				w.app.syncFailed.Set(false)
				w.app.status.Set("同步完成")
			}
			return
		}
		w.app.storeCachedSnapshot(snapshot)
	})
}

func (w *accountSyncWorker) postFailure(ac mc.Account, folder string, err, folderListErr error) {
	if err == nil {
		return
	}
	w.app.postUI(func() {
		current, ok := w.app.configAccountUI(ac.ID)
		if !ok || mailcache.Scope(current) != mailcache.Scope(ac) {
			return
		}
		box := w.app.box.Peek()
		if box.Account.ID != ac.ID || box.Folder != folder {
			return
		}
		msg := "同步失败 · " + err.Error()
		if folderListErr != nil && !strings.Contains(msg, folderListErr.Error()) {
			msg += "；" + folderListFailureText(folderListErr)
		}
		w.app.syncFailed.Set(true)
		w.app.status.Set(msg)
	})
}

func folderListFailureText(err error) string {
	if isCacheError(err) {
		return "文件夹列表本地保存失败 · " + err.Error()
	}
	return "文件夹列表刷新失败 · " + err.Error()
}

func (a *app) postUI(update func()) {
	if update == nil {
		return
	}
	if a.win == nil {
		update()
		return
	}
	a.win.Post(func() {
		if a.syncs == nil || a.syncs.stopped.Load() {
			return
		}
		update()
	})
}

func (a *app) configAccountUI(id string) (mc.Account, bool) {
	if a.config == nil {
		return mc.Account{}, false
	}
	cfg := a.config.Peek()
	if cfg == nil {
		return mc.Account{}, false
	}
	return accountByID(cfg.Accounts, id)
}

func (a *app) applyFolders(ac mc.Account, folders []mc.Folder) {
	a.directories[ac.ID] = folders
	for k, cached := range a.cache {
		if k[0] != ac.ID {
			continue
		}
		next := *cached
		next.Account = ac
		next.Folders = folders
		a.cache[k] = &next
		a.folderRevision[k]++
	}
	box := a.box.Peek()
	if box.Account.ID != ac.ID {
		return
	}
	next := *box
	next.Account = ac
	next.Folders = folders
	a.publish(&next)
}

func (a *app) storeCachedSnapshot(b *mailbox) {
	if b == nil || b.Account.ID == "" || b.Folder == "" {
		return
	}
	if len(a.cache) >= 12 {
		clear(a.cache)
	}
	if b.Folders != nil {
		a.directories[b.Account.ID] = b.Folders
	}
	k := [2]string{b.Account.ID, b.Folder}
	a.cache[k] = b
	a.folderRevision[k]++
}

func (a *app) requestFolderSync(ac mc.Account, folder string, force bool) {
	if a.syncs == nil || ac.ID == "" || folder == "" {
		return
	}
	keep := 0
	if box := a.box.Peek(); box.Account.ID == ac.ID && box.Folder == folder {
		keep = len(box.Items)
	}
	priority := 2
	if force {
		priority = 3
	}
	a.syncs.request(ac.ID, folder, folderSyncRequest{
		force: force, foldersForce: force, keep: keep, priority: priority,
	})
}

func (a *app) loadLocalFolder(ac mc.Account, folder string) {
	if a.disk == nil {
		return
	}
	k := [2]string{ac.ID, folder}
	revision := a.folderRevision[k]
	window := a.win
	app := a
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		// Read-only SQLite access is intentionally not serialized behind a
		// network refresh's queueMu: an in-memory-miss navigation still shows
		// the cached page promptly while another folder is syncing.
		page, err := app.disk.Load(ctx, ac, folder, 0, 100)
		if err != nil {
			return
		}
		update := func() {
			if app.syncs != nil && app.syncs.stopped.Load() {
				return
			}
			if app.folderRevision[k] != revision {
				return
			}
			current, ok := app.configAccountUI(ac.ID)
			if !ok || mailcache.Scope(current) != mailcache.Scope(ac) {
				return
			}
			snapshot := &mailbox{
				Account: current, Folder: folder,
				Folders: app.directories[ac.ID],
				Items:   page.Items, More: page.More,
			}
			if snapshot.Folders == nil && page.Folders != nil {
				snapshot.Folders = page.Folders
			}
			box := app.box.Peek()
			if box.Account.ID == ac.ID && box.Folder == folder {
				app.publish(snapshot)
			} else {
				app.storeCachedSnapshot(snapshot)
			}
		}
		if window == nil {
			update()
		} else {
			window.Post(update)
		}
	}()
}
