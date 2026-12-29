package mailsync

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

// enqueuePrefetch schedules one low-priority 100-message / 25 MiB batch after
// a successful folder sync. It is triggered by sync, never by a timer.
func (w *accountSyncWorker) enqueuePrefetch(ac account.Account, folder string, items []mail.Summary) {
	cache := w.cache()
	if cache == nil || w.session == nil || w.ctx.Err() != nil || w.coord == nil {
		return
	}
	cfg := w.coord.configNow()
	if cfg == nil {
		return
	}
	if latest, ok := accountByID(cfg.Accounts, ac.ID); ok {
		ac = latest
	}
	days := ac.OfflineWindow()
	if days <= 0 {
		return
	}
	batch := PrefetchBatch(items, days, time.Now())
	if len(batch) == 0 {
		return
	}
	for i := range w.prefetchQueue {
		if w.prefetchQueue[i].folder == folder {
			w.prefetchQueue[i].items = batch
			return
		}
	}
	w.prefetchSeq++
	w.prefetchQueue = append(w.prefetchQueue, prefetchTask{folder: folder, items: batch, seq: w.prefetchSeq})
}

func (w *accountSyncWorker) takePrefetch() (string, []mail.Summary, bool) {
	if len(w.prefetchQueue) == 0 || w.cache() == nil || w.ctx.Err() != nil {
		return "", nil, false
	}
	task := w.prefetchQueue[0]
	w.prefetchQueue = w.prefetchQueue[1:]
	return task.folder, task.items, true
}

// runPrefetchTask runs on the account's shared read-only session only when no
// folder request or due check is pending. A queued request cancels the batch
// between messages; unsaved items are queued again for later without opening a
// second connection.
func (w *accountSyncWorker) runPrefetchTask(folder string, items []mail.Summary) {
	cache := w.cache()
	if cache == nil || w.session == nil || w.ctx.Err() != nil || len(items) == 0 || w.coord == nil {
		return
	}
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	if ac.OfflineWindow() <= 0 {
		return
	}
	if ac.Protocol() == account.Gmail || items[0].IMAP != nil {
		items = slices.DeleteFunc(items, func(s mail.Summary) bool { return cache.HasBody(w.ctx, ac, folder, s) })
		if len(items) == 0 {
			return
		}
	}
	epoch := w.coord.prefetchEpoch()
	ctx, cancel := context.WithCancel(w.ctx)
	runKey := ac.ID + "\x00" + folder
	if !w.coord.beginPrefetch(runKey, cancel, epoch) {
		cancel()
		return
	}
	w.mu.Lock()
	w.prefetchCancel = cancel
	w.prefetchActiveKey = runKey
	w.mu.Unlock()

	done := map[MessageRef]bool{}
	err := w.session.PrefetchWithYield(ctx, folder, items, func(s mail.Summary, raw []byte) error {
		if err := cache.PutBody(ctx, ac, folder, s, raw); err != nil {
			return cacheError(err)
		}
		done[messageRef(ac, folder, s)] = true
		return nil
	}, w.prefetchShouldYield)
	w.mu.Lock()
	if w.prefetchActiveKey == runKey {
		w.prefetchCancel = nil
		w.prefetchActiveKey = ""
	}
	w.mu.Unlock()
	w.coord.endPrefetch(runKey)
	yielded := errors.Is(err, protocol.ErrPrefetchYield)
	canceled := ctx.Err() != nil || yielded
	cancel()
	if !canceled && err != nil && !IsCacheError(err) {
		// An actual transport/command failure may have invalidated the session.
		w.dropSession()
	}
	if w.ctx.Err() != nil {
		return
	}
	if canceled {
		var remaining []mail.Summary
		for _, item := range items {
			if !done[messageRef(ac, folder, item)] {
				remaining = append(remaining, item)
			}
		}
		if len(remaining) > 0 && ac.OfflineWindow() > 0 && w.cache() != nil {
			w.enqueuePrefetch(ac, folder, remaining)
		}
	}
	loadCtx, loadCancel := context.WithTimeout(w.ctx, time.Minute)
	defer loadCancel()
	meta := map[MessageRef]mail.Summary{}
	if len(done) > 0 {
		if page, loadErr := cache.Load(loadCtx, ac, folder, 0, max(100, w.loadedCount(folder))); loadErr == nil {
			for _, s := range page.Items {
				meta[messageRef(ac, folder, s)] = s
			}
		}
	}
	event := PrefetchEvent{Account: ac, Folder: folder, Canceled: canceled, Failed: !canceled && err != nil}
	for _, item := range items {
		ref := messageRef(ac, folder, item)
		if done[ref] {
			event.Done = append(event.Done, ref)
		}
	}
	for _, ref := range event.Done {
		if s, ok := meta[ref]; ok {
			event.Meta = append(event.Meta, s)
		}
	}
	w.coord.emit(event)
}

// prefetchShouldYield keeps background body prefetch from starving a due
// folder/list check or an IDLE server event. It never starts another timer.
func (w *accountSyncWorker) prefetchShouldYield() bool {
	if w.ctx.Err() != nil {
		return true
	}
	if idle, ok := w.session.(protocol.IdleSession); ok && idle.TakePendingEvent() {
		w.addRequest("INBOX", Request{Force: true, Priority: 3})
		return true
	}
	now := time.Now()
	p := w.policyNow()
	w.mu.Lock()
	if len(w.requests) > 0 {
		w.mu.Unlock()
		return true
	}
	for folder := range w.watched {
		if !folderDue(w.states[folder], now, w.intervalForLocked(folder, p)).After(now) {
			w.mu.Unlock()
			return true
		}
	}
	w.mu.Unlock()
	if due, _ := w.folderListDue(now); due {
		return true
	}
	return false
}

func messageRef(ac account.Account, folder string, s mail.Summary) MessageRef {
	return MessageRef{AccountID: ac.ID, Folder: folder, Validity: s.Validity, UID: uint32(s.UID)}
}

// PrefetchBatch picks the automatic background batch for an account's offline
// window in days. Zero days disables automatic prefetch; opening a message
// still caches its body on demand. The per-batch limits stay fixed.
func PrefetchBatch(items []mail.Summary, days int, now time.Time) []mail.Summary {
	if days <= 0 {
		return nil
	}
	cutoff := now.AddDate(0, 0, -days)
	var batch []mail.Summary
	var size int64
	for _, s := range items {
		if s.Cached || s.Date.Before(cutoff) || s.Size <= 0 || s.Size > 5<<20 {
			continue
		}
		if size+s.Size > 25<<20 || len(batch) >= 100 {
			break
		}
		batch = append(batch, s)
		size += s.Size
	}
	return batch
}
