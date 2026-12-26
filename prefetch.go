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
	var batch []mc.Summary
	cutoff := time.Now().AddDate(0, 0, -90)
	var size int64
	for _, s := range b.Items {
		if s.Cached || s.Date.Before(cutoff) || s.Size <= 0 || s.Size > 5<<20 {
			continue
		}
		if size+s.Size > 25<<20 || len(batch) >= 100 {
			break
		}
		batch = append(batch, s)
		size += s.Size
	}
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
					if done[next.key(s)] {
						next.Items[j].Cached = true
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
