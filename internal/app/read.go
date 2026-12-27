package app

import (
	"context"
	"fmt"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/outbox"
)

func (a *app) read(k key) {
	if a.Locked.Peek() {
		return
	}
	a.applyCacheLimits()
	a.Message.Set(nil)
	b := *a.Box.Peek()
	s, ok := a.locate(k)
	if !ok {
		return
	}
	a.runProgress(statusReading, "读取邮件", false, func(ctx context.Context, post func(func())) (func(), error) {
		show := func(m mc.Message, status string, snapshot outbox.Snapshot, queued bool) func() {
			return func() {
				m.Summary.Preview = mc.PreviewText(m.Body)
				m.Summary.HasAttachments = len(m.Attachments) > 0
				if queued {
					a.applyQueueSnapshot(snapshot)
					a.kickQueue()
				}
				if a.Chosen.Peek() != k {
					return
				}
				next := *a.Box.Peek()
				if at := next.Find(k); at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					if !next.Items[at].Seen && m.Summary.Seen {
						next.AdjustUnread(next.Folder, -1)
					}
					next.Items[at] = m.Summary
					a.publish(&next)
				}
				a.searchReplace(k, m.Summary)
				a.updatePicked(k, func(p *mc.Summary) { *p = m.Summary })
				a.Message.Set(&m)
				if status != "" {
					a.setStatus(statusPlain, status)
				}
			}
		}
		if a.disk != nil {
			if m, err := a.disk.Message(ctx, b.Account, b.Folder, s); err == nil {
				status := "已从本地读取"
				var snapshot outbox.Snapshot
				queued := false
				if !s.Seen {
					if err = a.outbox.Enqueue(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
						status = "已从本地读取，已读状态保存失败 · " + err.Error()
					} else {
						m.Summary.Seen = true
						snapshot, _ = a.snapshotQueue(ctx)
						queued = true
					}
				}
				return show(m, status, snapshot, queued), nil
			}
		}
		m, err := a.client.Read(ctx, b.Account, b.Folder, s)
		if err != nil {
			if s.Cached {
				post(func() {
					next := *a.Box.Peek()
					if at := next.Find(k); at >= 0 {
						next.Items = append([]mc.Summary(nil), next.Items...)
						next.Items[at].Cached = false
						a.publish(&next)
					}
					a.searchSetCached(k, false)
				})
			}
			return nil, fmt.Errorf("本地无可用正文 · %w", err)
		}
		status := ""
		var snapshot outbox.Snapshot
		queued := false
		if a.disk != nil {
			if err = a.disk.PutBody(ctx, b.Account, b.Folder, s, m.Raw); err == nil {
				m.Summary.Cached = true
				if !s.Seen {
					if err = a.outbox.Enqueue(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
						status = "邮件已打开，已读状态保存失败 · " + err.Error()
					} else {
						m.Summary.Seen = true
						snapshot, _ = a.snapshotQueue(ctx)
						queued = true
					}
				}
			} else {
				status = "邮件已打开，本地缓存失败 · " + err.Error()
				if !s.Seen {
					status += "；已读状态未同步"
				}
			}
		} else {
			if !s.Seen {
				status = "邮件已打开，本地缓存不可用，已读状态未同步"
			}
		}
		m.Raw = nil
		return show(m, status, snapshot, queued), nil
	})
}
