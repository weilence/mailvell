package app

import (
	"context"
	"fmt"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/operations"
	"github.com/weilence/mailvell/internal/mailcache"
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
	remoteHit := a.Search.Peek() != nil && a.Search.Peek().Remote && b.Find(k) < 0
	a.runProgress(statusReading, "读取邮件", false, func(ctx context.Context, post func(func())) (func(), error) {
		show := func(m mail.Message, status string, snapshot operations.Snapshot, queued bool) func() {
			m.Summary.Preview = codec.PreviewText(m.Body)
			m.Summary.HasAttachments = len(m.Attachments) > 0
			return func() {
				if queued {
					a.applyQueueSnapshot(snapshot)
					a.kickQueue()
				}
				if a.Chosen.Peek() != k {
					return
				}
				next := *a.Box.Peek()
				if at := next.Find(k); at < 0 {
					if next.AdjustUnread(s, m.Summary, next.Folder) {
						a.publish(&next)
					}
				} else if next.Items[at] != m.Summary {
					next.Items = append([]mail.Summary(nil), next.Items...)
					if !next.Items[at].Seen && m.Summary.Seen {
						next.AdjustUnread(next.Items[at], m.Summary, next.Folder)
					}
					next.Items[at] = m.Summary
					a.publish(&next)
				}
				a.searchReplace(k, m.Summary)
				if picked := a.Picked.Peek(); picked != nil && *picked != m.Summary {
					a.updatePicked(k, func(p *mail.Summary) { *p = m.Summary })
				}
				a.Message.Set(&m)
				a.warmNeighbors(&next, k)
				if status != "" {
					a.setStatus(statusPlain, status)
				}
			}
		}
		if a.disk != nil {
			if m, err := a.disk.Message(ctx, b.Account, b.Folder, s); err == nil {
				status := "已从本地读取"
				var snapshot operations.Snapshot
				queued := false
				if !s.Seen {
					if err = a.operations.Enqueue(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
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
						next.Items = append([]mail.Summary(nil), next.Items...)
						next.Items[at].Cached = false
						a.publish(&next)
					}
					a.searchSetCached(k, false)
				})
			}
			return nil, fmt.Errorf("本地无可用正文 · %w", err)
		}
		status := ""
		var snapshot operations.Snapshot
		queued := false
		if a.disk != nil {
			save := a.disk.PutBody
			if remoteHit {
				save = a.disk.PutSearchBody
			}
			if err = save(ctx, b.Account, b.Folder, s, m.Raw); err == nil {
				m.Summary.Cached = true
				if !s.Seen {
					if err = a.operations.Enqueue(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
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

func (a *app) stopWarming() {
	if a.warmCancel != nil {
		a.warmCancel()
		a.warmCancel = nil
	}
}

// Speculate only after the selected body has been delivered. Never start
// a network session or queue a read receipt for a neighbor.
func (a *app) warmNeighbors(b *mailbox, k key) {
	a.stopWarming()
	disk := a.disk
	if disk == nil || a.Search.Peek() != nil {
		return
	}
	i := b.Find(k)
	if i < 0 {
		return
	}
	var items []mail.Summary
	for _, j := range []int{i + 1, i - 1, i + 2, i - 2} {
		if j >= 0 && j < len(b.Items) && b.Items[j].Cached {
			items = append(items, b.Items[j])
		}
	}
	if len(items) == 0 {
		return
	}
	ac, folder := b.Account, b.Folder
	ctx, cancel := context.WithCancel(context.Background())
	a.warmCancel = cancel
	a.warmReads.Go(func() {
		defer cancel()
		for _, s := range items {
			if ctx.Err() != nil {
				return
			}
			disk.WarmMessage(ctx, ac, folder, s)
		}
	})
}
