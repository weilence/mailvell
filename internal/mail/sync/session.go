package mailsync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
)

func (w *accountSyncWorker) newSession(jobCtx context.Context, ac acct.Account) error {
	if w.coord == nil || w.coord.client == nil {
		return errors.New("邮件客户端不可用")
	}
	ctx, cancel := context.WithCancel(w.ctx)
	w.mu.Lock()
	w.sessionCancel = cancel
	w.mu.Unlock()
	// Opening belongs to this job, but a successful session outlives it.
	stop := context.AfterFunc(jobCtx, cancel)
	session, err := w.coord.client().Backend(ac).Open(ctx)
	stop()
	if err != nil {
		w.dropSession()
		if jobCtx.Err() != nil {
			return jobCtx.Err()
		}
		return err
	}
	w.session = session
	if jobCtx.Err() != nil {
		w.dropSession()
		return jobCtx.Err()
	}
	if ext, ok := session.(protocol.GmailIMAPSession); ok && (ext.HasGmailExtension() || len(w.sharedFolders) > 0) {
		w.foldersAt = time.Time{}
		w.foldersNext = time.Time{}
	}
	idle, ok := session.(protocol.IdleSession)
	w.idleUsable.Store(ok && idle.SupportsIdle() && !w.idleRejected.Load())
	return nil
}

func (w *accountSyncWorker) dropSession() {
	w.mu.Lock()
	if w.sessionCancel != nil {
		w.sessionCancel()
		w.sessionCancel = nil
	}
	w.mu.Unlock()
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

// IsCacheError reports whether an error originated in local persistence.
func IsCacheError(err error) bool {
	var local *localCacheError
	return errors.As(err, &local)
}

type folderUpdate struct {
	quiet   bool
	account acct.Account
	folder  string
	items   []mail.Summary
	more    bool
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
		if err := w.newSession(jobCtx, ac); err != nil {
			at := time.Now()
			w.recordFailure(folder, err, at)
			foldersDue, _ := w.folderListDue(at)
			if req.foldersForce || foldersDue {
				w.recordFoldersFailure(err, at)
				w.coord.emit(FolderListErrorEvent{Account: ac, Err: err})
			}
			w.coord.emit(FolderErrorEvent{Account: ac, Folder: folder, Err: err, LoadMore: req.more, RefreshID: req.refreshID})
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
			w.coord.emit(FolderUnchangedEvent{Account: ac, Folder: folder})
			return
		}
		// A status error or any difference falls through to the normal
		// EXAMINE-based incremental/full reconciliation.
	}
	update, err := w.syncFolder(jobCtx, ac, folder, req)
	at := time.Now()
	if err != nil {
		if jobCtx.Err() != nil || !IsCacheError(err) {
			w.dropSession()
		}
		w.recordFailure(folder, err, at)
		w.coord.emit(FolderErrorEvent{Account: ac, Folder: folder, Err: err, LoadMore: req.more, RefreshID: req.refreshID, FolderListErr: folderListErr})
		return
	}
	if !update.more {
		// The complete folder snapshot supplies its own unread total.
		w.unreadPending = slices.DeleteFunc(w.unreadPending, func(f string) bool { return f == folder })
	}
	if !req.more || ac.Protocol() == acct.Graph {
		w.lastCheck = at
		w.recordSuccess(folder, at)
	}
	if ac.Protocol() == acct.Graph {
		continuing := update.more && w.cache() != nil
		w.mu.Lock()
		w.states[folder].continuing = continuing
		w.mu.Unlock()
		if update.quiet {
			if !continuing {
				w.coord.emit(FolderUnchangedEvent{Account: ac, Folder: folder})
			}
			return
		}
	}
	w.setLoaded(folder, len(update.items))
	w.coord.emit(FolderUpdateEvent{
		Account: ac, Folder: folder, Items: update.items, More: update.more, LoadMore: req.more, RefreshID: req.refreshID, FolderListErr: folderListErr,
	})
	if !req.more {
		w.enqueuePrefetch(ac, folder, update.items)
	}
}

// probeOtherFolder cheaply verifies a non-selected, non-INBOX folder. It
// returns (true, nil) only when a reliable UIDVALIDITY+UIDNEXT+HIGHESTMODSEQ
// baseline and matching STATUS prove that no message state changed. Any
// missing CONDSTORE/NOMODSEQ/error returns false so the caller reconciles
// flags reliably with EXAMINE instead of trusting MESSAGES/UNSEEN counts.
func (w *accountSyncWorker) probeOtherFolder(ctx context.Context, ac acct.Account, folder string) (bool, error) {
	cache := w.cache()
	probe, supported := w.session.(protocol.StatusSession)
	if cache == nil || !supported || !probe.SupportsCondStore() {
		return false, nil
	}
	state, ok, err := cache.State(ctx, ac, folder)
	if err != nil {
		return false, cacheError(err)
	}
	if !ok || state.Validity == 0 || state.UIDNext == 0 || state.HighestModSeq == 0 {
		return false, nil
	}
	var status protocol.FolderStatus
	status, err = probe.Status(ctx, folder)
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

func (w *accountSyncWorker) refreshFolders(ctx context.Context, ac acct.Account) error {
	var folders []mail.Folder
	var statuses map[string]protocol.FolderStatus
	var combined bool
	var err error
	if probe, ok := w.session.(protocol.StatusSession); ok {
		folders, statuses, combined, err = probe.FoldersWithStatus(ctx)
	} else {
		folders, err = w.session.Folders(ctx)
	}
	now := time.Now()
	if err != nil {
		w.recordFoldersFailure(err, now)
		w.coord.emit(FolderListErrorEvent{Account: ac, Err: err})
		return err
	}
	w.mu.Lock()
	if ac.Protocol() == acct.Graph {
		clear(w.watched)
		for _, f := range folders {
			if f.Selectable {
				w.watched[f.Name] = true
			}
		}
	} else if mail.SharedViews(folders) {
		w.sharedFolders = folders
		w.trackLocked(w.selected)
	} else if len(w.sharedFolders) > 0 {
		w.sharedFolders = nil
		w.trackLocked("INBOX")
		w.trackLocked(w.selected)
	}
	w.mu.Unlock()
	w.foldersAt = now
	w.foldersFailedAt = time.Time{}
	w.foldersNext = time.Time{}
	w.foldersErr = nil
	w.foldersFailures = 0
	if combined {
		w.reconcileFolderStatuses(ctx, ac, statuses, now)
	}
	w.unreadPending = nil
	for _, f := range folders {
		if f.Selectable && !f.CountKnown {
			w.unreadPending = append(w.unreadPending, f.Name)
		}
	}
	w.coord.emit(FoldersEvent{Account: ac, Folders: folders})
	if cache := w.cache(); cache != nil {
		if err = cache.SaveFolders(ctx, ac, folders); err != nil {
			return cacheError(err)
		}
	}
	return nil
}

// reconcileFolderStatuses consumes LIST-STATUS metadata immediately at the
// probe timestamp. Unchanged folders are marked verified; any change, missing
// CONDSTORE/NOMODSEQ baseline or incomplete status queues a safe EXAMINE pass.
// Selected folders, INBOX and the currently executing folder are excluded.
func (w *accountSyncWorker) reconcileFolderStatuses(ctx context.Context, ac acct.Account, statuses map[string]protocol.FolderStatus, now time.Time) {
	cache := w.cache()
	if len(statuses) == 0 || cache == nil {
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
		state, ok, err := cache.State(ctx, ac, folder)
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
		w.addRequest(folder, Request{Force: true, Priority: 1})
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
		if err := w.newSession(jobCtx, ac); err != nil {
			at := time.Now()
			w.recordFoldersFailure(err, at)
			w.coord.emit(FolderListErrorEvent{Account: ac, Err: err})
			return
		}
	}
	if err := w.refreshFolders(jobCtx, ac); err != nil && !IsCacheError(err) {
		w.dropSession()
	}
}

// Fill missing counts after the initial mail page. Yield to interactive
// work between batches and keep count failures separate from mail sync.
func (w *accountSyncWorker) refreshUnread() {
	ac, ok := w.currentAccount()
	reader, supported := w.session.(protocol.UnreadSession)
	if !ok || !supported {
		w.unreadPending = nil
		return
	}
	n := min(4, len(w.unreadPending))
	batch := w.unreadPending[:n]
	w.unreadPending = w.unreadPending[n:]
	ctx, cancel := context.WithTimeout(w.ctx, w.policyNow().JobTimeout)
	defer cancel()
	// A large All Mail count may span multiple API pages. Let an explicit
	// navigation or refresh interrupt HTTP reads without closing IMAP.
	if ac.Protocol() == acct.Gmail {
		w.mu.Lock()
		w.unreadCancel = cancel
		if len(w.requests) > 0 {
			cancel()
		}
		w.mu.Unlock()
	}
	counts := reader.UnreadCounts(ctx, batch)
	if ac.Protocol() == acct.Gmail {
		w.mu.Lock()
		w.unreadCancel = nil
		w.mu.Unlock()
		if ctx.Err() == context.Canceled {
			for _, f := range batch {
				if _, ok := counts[f]; !ok {
					w.unreadPending = append(w.unreadPending, f)
				}
			}
		}
	}
	if len(counts) > 0 {
		w.coord.emit(UnreadEvent{Account: ac, Counts: counts})
	}
	if ctx.Err() != nil && ac.Protocol() == acct.IMAP {
		w.dropSession()
	}
}

func (w *accountSyncWorker) recordFoldersFailure(err error, now time.Time) {
	w.foldersFailures++
	w.foldersErr = err
	w.foldersFailedAt = now
	w.foldersNext = now.Add(backoffDuration(w.policyNow(), w.foldersFailures))
}

func (w *accountSyncWorker) syncFolder(ctx context.Context, ac acct.Account, folder string, req folderSyncRequest) (folderUpdate, error) {
	update := folderUpdate{account: ac, folder: folder}
	cache := w.cache()
	if cache == nil {
		if req.more {
			return update, cacheError(errors.New("本地缓存不可用"))
		}
		page, err := w.session.Page(ctx, folder, protocol.PageRequest{Limit: 100})
		if err != nil {
			return update, err
		}
		update.items, update.more = page.Items, page.More
		return update, nil
	}
	run := func(accountID string, blocked error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if blocked != nil && (accountID == "" || accountID == ac.ID) {
			return cacheError(fmt.Errorf("待同步操作未完成 · %w", blocked))
		}
		if session, ok := w.session.(protocol.GmailIMAPSession); ok && session.HasGmailExtension() && !session.GmailListReady() {
			return errors.New("尚未取得 Gmail 目录，保留现有缓存")
		}
		if session, ok := w.session.(protocol.GmailIMAPSession); ok && session.GmailSource(folder) != "" {
			source := session.GmailSource(folder)
			depth, known, err := cache.GmailIMAPState(ctx, ac, source, folder, req.more)
			if err != nil {
				return cacheError(err)
			}
			page, err := session.GmailPage(ctx, folder, depth, known)
			if err != nil {
				return err
			}
			if err = cache.StoreGmailIMAP(ctx, ac, folder, page, known); err != nil {
				return cacheError(err)
			}
		} else if ac.Protocol() == acct.Graph {
			state, _, err := cache.State(ctx, ac, folder)
			if err != nil {
				return cacheError(err)
			}
			d, err := w.session.Sync(ctx, folder, state, 100)
			if err != nil {
				return err
			}
			if err = cache.ApplySync(ctx, ac, folder, d); err != nil {
				return cacheError(err)
			}
			// Avoid decoding the entire growing folder for every continuation.
			if req.continuation && d.More {
				update.quiet = true
				update.more = true
				return nil
			}
			if !req.force && !req.more && req.refreshID == 0 && state.Cursor != "" && !d.More && !d.ResetFolder && len(d.Added) == 0 && len(d.Removed) == 0 {
				update.quiet = true
				return nil
			}
		} else if ac.Protocol() == acct.Gmail {
			if err := w.syncGmail(ctx, cache, ac, folder, req.more); err != nil {
				return err
			}
		} else if req.more {
			offset := req.offset
			if offset < 0 {
				offset = 0
			}
			page, err := w.session.Page(ctx, folder, protocol.PageRequest{Offset: uint32(offset), Limit: 100})
			if err != nil {
				return err
			}
			if err = cache.StorePage(ctx, ac, folder, storage.Page{Items: page.Items, More: page.More, Cursor: page.Cursor, NextPage: page.NextPage}, false); err != nil {
				return cacheError(err)
			}
		} else {
			state, ok, err := cache.State(ctx, ac, folder)
			if err != nil {
				return cacheError(err)
			}
			if !ok {
				page, err := w.session.Page(ctx, folder, protocol.PageRequest{Limit: 100})
				if err != nil {
					return err
				}
				p := storage.Page{
					Items: page.Items, More: page.More, Cursor: page.Cursor, NextPage: page.NextPage,
					Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
				}
				if err = cache.StorePage(ctx, ac, folder, p, true); err != nil {
					return cacheError(err)
				}
			} else {
				changes, err := w.session.Sync(ctx, folder, state, 100)
				if err != nil {
					return err
				}
				if changes.Full {
					page := changes.FullPage
					if page == nil {
						loaded, listErr := w.session.Page(ctx, folder, protocol.PageRequest{Limit: 100})
						if listErr != nil {
							return listErr
						}
						page = &loaded
					}
					p := storage.Page{
						Items: page.Items, More: page.More, Cursor: page.Cursor, NextPage: page.NextPage,
						Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
					}
					if err = cache.StorePage(ctx, ac, folder, p, true); err != nil {
						return cacheError(err)
					}
				} else if err = cache.ApplySync(ctx, ac, folder, changes); err != nil {
					return cacheError(err)
				}
				// A successful incremental result has now atomically advanced the
				// folder baseline together with every flag/UID change above.
			}
		}
		if err := cache.ReapplyQueue(ctx, ac); err != nil {
			return cacheError(err)
		}
		loaded, err := cache.LoadFolder(ctx, ac, folder)
		if err != nil {
			return cacheError(err)
		}
		update.items, update.more = loaded.Items, loaded.More
		return nil
	}
	var err error
	if w.coord.queue != nil {
		err = w.coord.queue.FlushExclusive(ctx, run)
	} else {
		err = run("", nil)
	}
	if err != nil {
		return update, err
	}
	return update, nil
}

// A Gmail history pass reconciles every label. Only the first visit to
// a label or an explicit load-more needs a messages.list call.
func (w *accountSyncWorker) syncGmail(ctx context.Context, cache *storage.Cache, ac acct.Account, folder string, more bool) error {
	state, ok, err := cache.State(ctx, ac, folder)
	if err != nil {
		return cacheError(err)
	}
	request := protocol.PageRequest{Limit: 100}
	reset := !ok
	if ok {
		delta, err := w.session.Sync(ctx, folder, state, 100)
		if err != nil {
			return err
		}
		if delta.Full {
			reset = true
		} else {
			if err = cache.ApplySync(ctx, ac, folder, delta); err != nil {
				return cacheError(err)
			}
			if !state.NeedsPage {
				if !more || state.NextPage == "" {
					return nil
				}
				request.Token = state.NextPage
			}
			request.Cursor = delta.Cursor
		}
	}
	page, err := w.session.Page(ctx, folder, request)
	if err != nil {
		return err
	}
	if err = cache.StorePage(ctx, ac, folder, storage.Page{Items: page.Items, Validity: page.Validity, Cursor: page.Cursor, NextPage: page.NextPage, Reset: reset}, request.Token == ""); err != nil {
		return cacheError(err)
	}
	if reset {
		// All other labels lost their page tokens. Ignore their old freshness
		// timestamps on the next visit.
		w.mu.Lock()
		clear(w.states)
		w.mu.Unlock()
	}
	return nil
}

func (w *accountSyncWorker) waitIdle(wait time.Duration) {
	p := w.policyNow()
	if wait > p.IdleWait {
		wait = p.IdleWait
	}
	idle, ok := w.session.(protocol.IdleSession)
	if !ok {
		return
	}
	if idle.Selected() != "INBOX" {
		selectCtx, cancel := context.WithTimeout(w.ctx, p.JobTimeout)
		err := idle.SelectReadOnly(selectCtx, "INBOX")
		cancel()
		if err != nil {
			w.handleIdleError(err)
			return
		}
	}
	event, err := idle.Idle(w.ctx, w.wake, wait)
	if err != nil {
		w.handleIdleError(err)
		return
	}
	w.idleUsable.Store(true)
	if event {
		w.addRequest("INBOX", Request{Force: true, Priority: 3})
	}
}

func (w *accountSyncWorker) canIdle() bool {
	p := w.policyNow()
	idle, ok := w.session.(protocol.IdleSession)
	if !ok || w.idleRejected.Load() || !w.idleUsable.Load() || p.IdleWait <= 0 || !idle.SupportsIdle() {
		return false
	}
	w.mu.Lock()
	watching := w.watched["INBOX"] || len(w.sharedFolders) > 0
	w.mu.Unlock()
	return watching
}

func (w *accountSyncWorker) handleIdleError(err error) {
	if w.ctx.Err() != nil {
		return
	}
	if errors.Is(err, protocol.ErrIdleUnsupported) || errors.Is(err, protocol.ErrIdleRejected) {
		// A server that advertises IDLE but rejects it falls back to polling.
		w.idleRejected.Store(true)
		w.idleUsable.Store(false)
		return
	}
	w.idleUsable.Store(false)
	w.dropSession()
	w.recordFailure("INBOX", err, time.Now())
}
