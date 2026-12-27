package main

import (
	"context"
	"errors"
	"time"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// stopPrefetch cancels every account's in-flight background body batch. It
// is used when automatic offline settings change or the window closes, never
// merely because the user moves to another folder.
func (a *app) stopPrefetch() {
	a.prefetchMu.Lock()
	a.prefetchGeneration++
	for key, cancel := range a.prefetchCancels {
		cancel()
		delete(a.prefetchCancels, key)
	}
	a.cancelPrefetch = nil
	a.prefetchMu.Unlock()
}

func (a *app) prefetchEpoch() uint64 {
	a.prefetchMu.Lock()
	defer a.prefetchMu.Unlock()
	return a.prefetchGeneration
}

func (a *app) beginPrefetch(key string, cancel context.CancelFunc, epoch uint64) bool {
	a.prefetchMu.Lock()
	defer a.prefetchMu.Unlock()
	if epoch != a.prefetchGeneration {
		return false
	}
	if a.prefetchCancels == nil {
		a.prefetchCancels = make(map[string]context.CancelFunc)
	}
	a.prefetchCancels[key] = cancel
	a.cancelPrefetch = cancel
	return true
}

func (a *app) endPrefetch(key string) {
	a.prefetchMu.Lock()
	delete(a.prefetchCancels, key)
	if len(a.prefetchCancels) == 0 {
		a.cancelPrefetch = nil
	}
	a.prefetchMu.Unlock()
}

// enqueuePrefetch schedules one low-priority 100-message / 25 MiB batch after
// a successful folder sync. It is triggered by sync, never by a timer.
func (w *accountSyncWorker) enqueuePrefetch(ac mc.Account, folder string, items []mc.Summary) {
	if w.app.disk == nil || w.session == nil || w.ctx.Err() != nil {
		return
	}
	cfg := w.app.queueCfg.Load()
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
	batch := prefetchBatch(items, days, time.Now())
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

func (w *accountSyncWorker) takePrefetch() (string, []mc.Summary, bool) {
	if len(w.prefetchQueue) == 0 || w.app.disk == nil || w.ctx.Err() != nil {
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
func (w *accountSyncWorker) runPrefetchTask(folder string, items []mc.Summary) {
	if w.app.disk == nil || w.session == nil || w.ctx.Err() != nil || len(items) == 0 {
		return
	}
	ac, ok := w.currentAccount()
	if !ok {
		return
	}
	if ac.OfflineWindow() <= 0 {
		return
	}
	epoch := w.app.prefetchEpoch()
	ctx, cancel := context.WithCancel(w.ctx)
	runKey := ac.ID + "\x00" + folder
	if !w.app.beginPrefetch(runKey, cancel, epoch) {
		cancel()
		return
	}
	w.mu.Lock()
	w.prefetchCancel = cancel
	w.prefetchActiveKey = runKey
	w.mu.Unlock()

	done := map[key]bool{}
	err := w.session.PrefetchWithYield(ctx, folder, items, func(s mc.Summary, raw []byte) error {
		if err := w.app.disk.PutBody(ctx, ac, folder, s, raw); err != nil {
			return cacheError(err)
		}
		done[key{ac.ID, folder, s.Validity, uint32(s.UID)}] = true
		return nil
	}, w.prefetchShouldYield)
	w.mu.Lock()
	if w.prefetchActiveKey == runKey {
		w.prefetchCancel = nil
		w.prefetchActiveKey = ""
	}
	w.mu.Unlock()
	w.app.endPrefetch(runKey)
	yielded := errors.Is(err, mc.ErrPrefetchYield)
	canceled := ctx.Err() != nil || yielded
	cancel()
	if !canceled && err != nil && !isCacheError(err) {
		// An actual transport/command failure may have invalidated the session.
		w.dropSession()
	}
	if w.ctx.Err() != nil {
		return
	}
	if canceled {
		var remaining []mc.Summary
		for _, item := range items {
			if !done[key{ac.ID, folder, item.Validity, uint32(item.UID)}] {
				remaining = append(remaining, item)
			}
		}
		if len(remaining) > 0 && ac.OfflineWindow() > 0 && w.app.disk != nil {
			w.enqueuePrefetch(ac, folder, remaining)
		}
	}
	loadCtx, loadCancel := context.WithTimeout(w.ctx, time.Minute)
	defer loadCancel()
	meta := map[key]mc.Summary{}
	if len(done) > 0 {
		if page, loadErr := w.app.disk.Load(loadCtx, ac, folder, 0, max(100, w.loadedCount(folder))); loadErr == nil {
			for _, s := range page.Items {
				meta[key{ac.ID, folder, s.Validity, uint32(s.UID)}] = s
			}
		}
	}
	w.app.postUI(func() {
		current, ok := w.app.configAccountUI(ac.ID)
		if !ok || mailcache.Scope(current) != mailcache.Scope(ac) {
			return
		}
		box := w.app.box.Peek()
		if box.Account.ID == ac.ID && box.Folder == folder {
			next := *box
			if len(done) > 0 {
				next.Items = append([]mc.Summary(nil), box.Items...)
				for j, s := range next.Items {
					k := next.key(s)
					if !done[k] {
						continue
					}
					next.Items[j].Cached = true
					if m, found := meta[k]; found {
						next.Items[j].Preview = m.Preview
						next.Items[j].HasAttachments = m.HasAttachments
					}
				}
				w.app.publish(&next)
			}
		} else if len(done) > 0 {
			if cached := w.app.cache[[2]string{ac.ID, folder}]; cached != nil {
				next := *cached
				next.Items = append([]mc.Summary(nil), cached.Items...)
				for j, s := range next.Items {
					k := next.key(s)
					if !done[k] {
						continue
					}
					next.Items[j].Cached = true
					if m, found := meta[k]; found {
						next.Items[j].Preview = m.Preview
						next.Items[j].HasAttachments = m.HasAttachments
					}
				}
				w.app.storeCachedSnapshot(&next)
			}
		}
		if !canceled && err != nil && w.app.status.Peek() == "同步完成" {
			w.app.status.Set("后台缓存未完成，下次同步时重试")
		}
	})
}

// prefetchShouldYield keeps background body prefetch from starving a due
// folder/list check or an IDLE server event. It never starts another timer.
func (w *accountSyncWorker) prefetchShouldYield() bool {
	if w.ctx.Err() != nil {
		return true
	}
	if w.session != nil && w.session.TakePendingEvent() {
		w.addRequest("INBOX", folderSyncRequest{force: true, priority: 3})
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

// prefetchBatch picks the automatic background batch for an account's offline
// window in days. Zero days disables automatic prefetch; opening a message
// still caches its body on demand. The per-batch limits stay fixed.
func prefetchBatch(items []mc.Summary, days int, now time.Time) []mc.Summary {
	if days <= 0 {
		return nil
	}
	cutoff := now.AddDate(0, 0, -days)
	var batch []mc.Summary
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
