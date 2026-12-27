package main

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (a *app) stopPrefetch() {
	if a.cancelPrefetch != nil {
		a.cancelPrefetch()
		a.cancelPrefetch = nil
	}
}

// Switching folders cancels the batch without tying up interactive reads.
func (a *app) prefetch(b mailbox) {
	if a.disk == nil {
		return
	}
	a.applyCacheLimits()
	days := b.Account.OfflineWindow()
	if latest, ok := accountByID(a.config.Peek().Accounts, b.Account.ID); ok {
		days = latest.OfflineWindow()
	}
	if days <= 0 {
		return
	}
	batch := prefetchBatch(b.Items, days, time.Now())
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelPrefetch = cancel
	window := ui.Current()
	go func() {
		done := map[key]bool{}
		err := a.client.Prefetch(ctx, b.Account, b.Folder, batch, func(s mc.Summary, raw []byte) error {
			if err := a.disk.PutBody(ctx, b.Account, b.Folder, s, raw); err != nil {
				return err
			}
			done[b.key(s)] = true
			return nil
		})
		meta := map[key]mc.Summary{}
		if len(done) > 0 {
			if page, e := a.disk.Load(ctx, b.Account, b.Folder, 0, len(b.Items)); e == nil {
				for _, s := range page.Items {
					meta[b.key(s)] = s
				}
			}
		}
		window.Post(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			a.cancelPrefetch = nil
			next := *a.box.Peek()
			if next.Account.ID != b.Account.ID || next.Folder != b.Folder {
				return
			}
			if len(done) > 0 {
				next.Items = append([]mc.Summary(nil), next.Items...)
				for j, s := range next.Items {
					k := next.key(s)
					if !done[k] {
						continue
					}
					next.Items[j].Cached = true
					if m, ok := meta[k]; ok {
						next.Items[j].Preview = m.Preview
						next.Items[j].HasAttachments = m.HasAttachments
					}
				}
				a.publish(&next)
			}
			if err != nil && a.status.Peek() == "同步完成" {
				a.status.Set("后台缓存未完成，下次同步时重试")
			}
		})
	}()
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
