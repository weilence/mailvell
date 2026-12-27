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
	FolderFresh     time.Duration
	FolderListFresh time.Duration
	JobTimeout      time.Duration
	BackoffBase     time.Duration
	BackoffMax      time.Duration
	IdleWait        time.Duration
}

func defaultSyncPolicy() syncPolicy {
	return syncPolicy{
		FolderFresh:     3 * time.Minute,
		FolderListFresh: 15 * time.Minute,
		JobTimeout:      3 * time.Minute,
		BackoffBase:     5 * time.Second,
		BackoffMax:      5 * time.Minute,
		IdleWait:        20 * time.Minute,
	}
}

type syncCoordinator struct {
	app     *app
	ctx     context.Context
	cancel  context.CancelFunc
	policy  syncPolicy
	mu      sync.Mutex
	workers map[string]*accountSyncWorker
	stopped atomic.Bool
	wg      sync.WaitGroup
}

func newSyncCoordinator(a *app) *syncCoordinator {
	ctx, cancel := context.WithCancel(context.Background())
	return &syncCoordinator{
		app: a, ctx: ctx, cancel: cancel, policy: defaultSyncPolicy(),
		workers: make(map[string]*accountSyncWorker),
	}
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
	policy := c.policy
	w := &accountSyncWorker{
		app: c.app, accountID: accountID, ctx: ctx, cancel: cancel,
		policy: policy, wake: make(chan struct{}, 1),
		requests: make(map[string]folderSyncRequest),
		watched:  make(map[string]bool),
		loaded:   make(map[string]int),
		states:   make(map[string]*folderSyncState),
	}
	c.workers[accountID] = w
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		w.run()
	}()
	return w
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
	policy    syncPolicy
	wake      chan struct{}

	mu       sync.Mutex
	nextSeq  uint64
	requests map[string]folderSyncRequest
	watched  map[string]bool
	loaded   map[string]int
	states   map[string]*folderSyncState
	inflight string

	session         *mc.Session
	foldersAt       time.Time
	foldersNext     time.Time
	foldersErr      error
	foldersFailures int
	idleBroken      bool
}

func (w *accountSyncWorker) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *accountSyncWorker) addRequest(folder string, req folderSyncRequest) {
	w.mu.Lock()
	w.watched[folder] = true
	if req.keep > w.loaded[folder] {
		w.loaded[folder] = req.keep
	}
	if !req.force && !req.more {
		if st := w.states[folder]; st != nil {
			now := time.Now()
			if st.lastError == nil && !st.lastSuccess.IsZero() && now.Before(st.lastSuccess.Add(w.policy.FolderFresh)) {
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
		if folder, req, ok := w.takeReady(now); ok {
			w.execute(folder, req)
			continue
		}
		if due, _ := w.folderListDue(now); due {
			w.refreshFoldersOnly()
			continue
		}
		wait := w.nextWait(now)
		if wait <= 0 {
			wait = time.Millisecond
		}
		if w.canIdle() {
			w.waitIdle(wait)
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
	}
}

func (w *accountSyncWorker) takeReady(now time.Time) (string, folderSyncRequest, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var chosen string
	var req folderSyncRequest
	found := false
	for folder, r := range w.requests {
		if !found || r.seq < req.seq {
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
	var dueAt time.Time
	for folder := range w.watched {
		st := w.states[folder]
		due := folderDue(st, now, w.policy.FolderFresh)
		if due.After(now) {
			continue
		}
		if !found || due.Before(dueAt) || (due.Equal(dueAt) && folder < chosen) {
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
		return chosen, req, true
	}
	return "", folderSyncRequest{}, false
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
	st.nextAttempt = now.Add(w.backoff(st.failures))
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
	delay := w.policy.BackoffBase
	if delay <= 0 {
		delay = time.Second
	}
	for i := 1; i < failures; i++ {
		delay *= 2
		if w.policy.BackoffMax > 0 && delay >= w.policy.BackoffMax {
			break
		}
	}
	if w.policy.BackoffMax > 0 && delay > w.policy.BackoffMax {
		delay = w.policy.BackoffMax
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
	next := w.foldersAt.Add(w.policy.FolderListFresh)
	return !now.Before(next), next
}

func (w *accountSyncWorker) nextWait(now time.Time) time.Duration {
	var earliest time.Time
	consider := func(t time.Time) {
		if earliest.IsZero() || t.Before(earliest) {
			earliest = t
		}
	}
	w.mu.Lock()
	if len(w.requests) > 0 {
		w.mu.Unlock()
		return time.Millisecond
	}
	for folder := range w.watched {
		consider(folderDue(w.states[folder], now, w.policy.FolderFresh))
	}
	w.mu.Unlock()
	if due, next := w.folderListDue(now); due {
		consider(now)
	} else {
		consider(next)
	}
	if earliest.IsZero() {
		if w.policy.FolderFresh > 0 {
			return w.policy.FolderFresh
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
	return nil
}

func (w *accountSyncWorker) dropSession() {
	if w.session != nil {
		_ = w.session.Close()
		w.session = nil
	}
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

func (w *accountSyncWorker) execute(folder string, req folderSyncRequest) {
	defer w.clearInflight(folder)
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	now := time.Now()
	if !req.more && !req.force {
		w.mu.Lock()
		st := w.states[folder]
		skip := false
		if st != nil {
			if st.lastError == nil && !st.lastSuccess.IsZero() && now.Before(st.lastSuccess.Add(w.policy.FolderFresh)) {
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
	jobCtx, cancel := context.WithTimeout(w.ctx, w.policy.JobTimeout)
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
		w.maybePrefetch(ac, folder, update.items)
	}
}

func (w *accountSyncWorker) refreshFolders(ctx context.Context, ac mc.Account) error {
	folders, err := w.session.Folders(ctx)
	now := time.Now()
	if err != nil {
		w.recordFoldersFailure(err, now)
		w.postFoldersFailure(ac, err)
		return err
	}
	w.foldersAt = now
	w.foldersNext = time.Time{}
	w.foldersErr = nil
	w.foldersFailures = 0
	w.postFolders(ac, folders)
	if w.app.disk != nil {
		if err = w.app.disk.SaveFolders(ctx, ac, folders); err != nil {
			return cacheError(err)
		}
	}
	return nil
}

func (w *accountSyncWorker) refreshFoldersOnly() {
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	jobCtx, cancel := context.WithTimeout(w.ctx, w.policy.JobTimeout)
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
	w.foldersNext = now.Add(w.backoff(w.foldersFailures))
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
	if wait > w.policy.IdleWait {
		wait = w.policy.IdleWait
	}
	if w.session.Selected() != "INBOX" {
		selectCtx, cancel := context.WithTimeout(w.ctx, w.policy.JobTimeout)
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
	if event {
		w.addRequest("INBOX", folderSyncRequest{force: true})
	}
}

func (w *accountSyncWorker) canIdle() bool {
	if w.session == nil || w.idleBroken || w.policy.IdleWait <= 0 || !w.session.SupportsIdle() {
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
		w.idleBroken = true
		w.dropSession()
		return
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		// A server that advertises IDLE but rejects it falls back to polling.
		w.idleBroken = true
		w.dropSession()
		return
	}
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
	a.syncs.request(ac.ID, folder, folderSyncRequest{
		force: force, foldersForce: force, keep: keep,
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
