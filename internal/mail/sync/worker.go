package mailsync

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
)

type folderSyncState struct {
	continuing  bool
	lastAttempt time.Time
	lastSuccess time.Time
	lastError   error
	failures    int
	nextAttempt time.Time
}

type accountSyncWorker struct {
	coord     *Coordinator
	accountID string
	ctx       context.Context
	cancel    context.CancelFunc
	wake      chan struct{}

	mu            sync.Mutex
	nextSeq       uint64
	access        map[string]uint64
	accessID      uint64
	requests      map[string]Request
	watched       map[string]bool
	sharedFolders []mail.Folder
	unreadCancel  context.CancelFunc
	sessionCancel context.CancelFunc
	loaded        map[string]int
	states        map[string]*folderSyncState
	inflight      string
	selected      string
	wakeAt        time.Time

	unreadPending     []string
	session           protocol.MailboxSession
	lastCheck         time.Time
	reported          AccountStatusEvent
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
	items  []mail.Summary
	seq    uint64
}

// MaxTrackedFolders bounds the number of background-watched folders per
// account, including INBOX and the selected folder.
const MaxTrackedFolders = 12

func (w *accountSyncWorker) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *accountSyncWorker) policyNow() Policy {
	if w != nil && w.coord != nil {
		return w.coord.policyNow()
	}
	return DefaultPolicy()
}

func (w *accountSyncWorker) intervalForLocked(folder string, p Policy) time.Duration {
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
	// A single history poll covers all Gmail labels. Explicit requests
	// still load the requested label, even if it isn't currently selected.
	ac, ok := w.currentAccount()
	if ok && ac.Protocol() == account.Graph {
		if folder != "" {
			w.watched[folder] = true
		}
		return
	}
	if ok && ac.Protocol() == account.Gmail {
		clear(w.watched)
		folder = w.selected
		if folder == "" {
			folder = "INBOX"
		}
	}
	if len(w.sharedFolders) > 0 {
		// All ordinary labels share one scan. Spam and trash have their
		// own UID namespaces and remain independently refreshable.
		clear(w.watched)
		folder = w.selected
		for _, f := range w.sharedFolders {
			if f.Role != mail.RoleJunk && f.Role != mail.RoleTrash {
				continue
			}
			if f.Name == folder || w.states[f.Name] != nil {
				w.watched[f.Name] = true
			}
			if f.Name == folder {
				folder = ""
			}
		}
		if folder == "" {
			folder = "INBOX"
		}
	}
	if folder == "" {
		return
	}
	w.watched[folder] = true
	w.accessID++
	w.access[folder] = w.accessID
	for len(w.watched) > MaxTrackedFolders {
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
	w.trackLocked(folder)
	wakeAt := w.wakeAt
	w.mu.Unlock()
	// A newly selected folder becomes high-frequency immediately. If it is
	// stale under the selected role, addRequest queues one pass; if it is
	// still fresh, no IMAP wake is generated for rapid cached switches.
	if folder != "" {
		w.addRequest(folder, Request{Priority: 2, enteringInbox: folder == "INBOX"})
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

func (w *accountSyncWorker) addRequest(folder string, req Request) {
	p := w.policyNow()
	w.mu.Lock()
	w.trackLocked(folder)
	if req.Keep > w.loaded[folder] {
		w.loaded[folder] = req.Keep
	}
	if st := w.states[folder]; req.enteringInbox && st != nil && st.lastError == nil && !st.lastSuccess.IsZero() && time.Since(st.lastSuccess) >= 30*time.Second && w.inflight != folder {
		req.Force = true
	}
	if !req.Force && !req.More {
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
		old.reconnect = old.reconnect || req.reconnect
		old.Force = old.Force || req.Force
		old.FoldersForce = old.FoldersForce || req.FoldersForce
		if req.RefreshID != 0 {
			old.RefreshID = req.RefreshID
		}
		if req.More {
			old.More = true
			old.Offset = req.Offset
		}
		if req.Keep > old.Keep {
			old.Keep = req.Keep
		}
		if req.Priority > old.Priority {
			old.Priority = req.Priority
		}
		w.requests[folder] = old
	} else if w.inflight == folder && !req.Force && !req.More {
		// The pass already running for this folder will leave it fresh.
		w.mu.Unlock()
		return
	} else {
		w.nextSeq++
		req.seq = w.nextSeq
		w.requests[folder] = req
	}
	if req.reconnect && w.sessionCancel != nil {
		// Interrupt half-open connections, including a blocked IDLE DONE.
		// Close remains the responsibility of the worker.
		w.sessionCancel()
	}
	if w.unreadCancel != nil {
		w.unreadCancel()
	}
	if w.prefetchCancel != nil {
		// Yield a background body batch to a real folder request.
		w.prefetchCancel()
	}
	w.mu.Unlock()
	w.signal()
}

func (w *accountSyncWorker) currentAccount() (account.Account, bool) {
	if w.coord == nil {
		return account.Account{}, false
	}
	cfg := w.coord.configNow()
	if cfg == nil {
		return account.Account{}, false
	}
	return accountByID(cfg.Accounts, w.accountID)
}

func (w *accountSyncWorker) run() {
	defer w.dropSession()
	for {
		if w.ctx.Err() != nil {
			return
		}
		ac, ok := w.currentAccount()
		if !ok {
			return
		}
		w.reportStatus(ac)
		now := time.Now()
		if task, ok := w.nextTask(now); ok {
			w.clearWakeAt()
			if task.req.reconnect {
				w.dropSession()
			}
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
	taskUnread
	taskPrefetch
)

type syncTask struct {
	kind   syncTaskKind
	folder string
	req    folderSyncRequest
	items  []mail.Summary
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
	if folder := w.takeContinuation(); folder != "" {
		return syncTask{kind: taskFolder, folder: folder, req: folderSyncRequest{force: true, continuation: true}}, true
	}
	if w.session != nil && len(w.unreadPending) > 0 {
		return syncTask{kind: taskUnread}, true
	}
	if folder, items, ok := w.takePrefetch(); ok {
		return syncTask{kind: taskPrefetch, folder: folder, items: items}, true
	}
	return syncTask{}, false
}

// Resume paged deltas after user requests and due polls. Among incomplete
// folders, prioritize the one that has waited longest.
func (w *accountSyncWorker) takeContinuation() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var chosen string
	for folder := range w.watched {
		st := w.states[folder]
		if st == nil || !st.continuing || st.lastError != nil {
			continue
		}
		if chosen == "" || st.lastSuccess.Before(w.states[chosen].lastSuccess) {
			chosen = folder
		}
	}
	if chosen != "" {
		w.inflight = chosen
	}
	return chosen
}

func (w *accountSyncWorker) takeRequest() (string, folderSyncRequest, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var chosen string
	var req Request
	found := false
	for folder, r := range w.requests {
		if !found || r.Priority > req.Priority || (r.Priority == req.Priority && r.seq < req.seq) {
			chosen, req, found = folder, r, true
		}
	}
	if found {
		// Fetching an older page cannot satisfy a forced check for new mail.
		if req.More && req.Force {
			w.requests[chosen] = Request{Force: true, Priority: req.Priority, seq: req.seq}
		} else {
			delete(w.requests, chosen)
		}
		w.inflight = chosen
		return chosen, folderSyncRequest{
			reconnect: req.reconnect, force: req.Force, foldersForce: req.FoldersForce, more: req.More,
			offset: req.Offset, seq: req.seq, priority: req.Priority, refreshID: req.RefreshID,
		}, true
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
			req = folderSyncRequest{}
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

func (w *accountSyncWorker) executeTask(task syncTask) {
	switch task.kind {
	case taskFolder:
		w.execute(task.folder, task.req)
	case taskFolderList:
		w.refreshFoldersOnly()
	case taskUnread:
		w.refreshUnread()
	case taskPrefetch:
		w.runPrefetchTask(task.folder, task.items)
	}
}

// folderSyncRequest is the worker-internal form of Request.
type folderSyncRequest struct {
	continuation bool
	reconnect    bool
	force        bool
	foldersForce bool
	more         bool
	offset       int
	seq          uint64
	priority     int
	refreshID    uint64
}

func (w *accountSyncWorker) cache() *storage.Cache {
	if w == nil || w.coord == nil || w.coord.cache == nil {
		return nil
	}
	return w.coord.cache()
}
