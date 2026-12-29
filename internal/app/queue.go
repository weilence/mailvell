package app

import (
	"context"
	"fmt"
	"strconv"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/outbox"
)

func (a *app) updateConfig(next mc.Config) {
	old := mc.Config{}
	if prev := a.Config.Peek(); prev != nil {
		old = *prev
	}
	if a.RefreshRequest.Peek() != 0 {
		current := a.Box.Peek().Account
		if updated, ok := accountByID(next.Accounts, current.ID); !ok ||
			current.Grant != updated.Grant || mailcache.Scope(current) != mailcache.Scope(updated) {
			a.RefreshRequest.Set(0)
		}
	}
	a.Config.Set(&next)
	if a.outbox != nil {
		a.outbox.UpdateConfig(next)
	}
	a.applyCacheLimits()
	if a.syncs != nil {
		a.syncs.UpdateConfig(next)
	}
	if old.EffectiveSync().DraftDebounceMilliseconds != next.EffectiveSync().DraftDebounceMilliseconds {
		a.rescheduleDraftSaves()
	}
	a.kickQueue()
}

func (a *app) kickQueue() {
	if a.outbox != nil {
		a.outbox.Kick()
	}
}

func (a *app) snapshotQueue(ctx context.Context) (outbox.Snapshot, bool) {
	if a.disk == nil || a.outbox == nil {
		return outbox.Snapshot{}, false
	}
	return a.outbox.Snapshot(ctx)
}

func (a *app) applyQueueSnapshot(s outbox.Snapshot) {
	a.QueuePending.Set(s.Pending)
	a.QueueFailed.Set(s.Failed)
	a.QueueReason.Set(s.Reason)
	a.QueueWait.Set("")
}

func (a *app) loadQueueState() {
	if a.disk == nil {
		return
	}
	if s, ok := a.snapshotQueue(context.Background()); ok {
		a.applyQueueSnapshot(s)
	}
}

func (a *app) handleOutboxEvent(ev outbox.Event) {
	switch e := ev.(type) {
	case outbox.QueueStateEvent:
		a.postQueueState(e)
	}
}

func (a *app) postQueueState(e outbox.QueueStateEvent) {
	if a.Win == nil || a.outbox == nil || a.outbox.Stopped() {
		return
	}
	wait := ""
	if e.Transient != nil {
		wait = e.Transient.Error()
	}
	a.Win.Post(func() {
		if a.outbox.Stopped() {
			return
		}
		snapshot := e.Snapshot
		a.QueuePending.Set(snapshot.Pending)
		a.QueueFailed.Set(snapshot.Failed)
		a.QueueReason.Set(snapshot.Reason)
		a.QueueWait.Set(wait)
		switch {
		case snapshot.Failed > 0:
			msg := "待同步操作未完成"
			if snapshot.Reason != "" {
				msg += " · " + snapshot.Reason
			}
			a.setStatus(statusPlain, msg)
		case e.Transient != nil:
			a.setStatus(statusPlain, fmt.Sprintf("待同步 %d 项，稍后自动重试 · %s", snapshot.Pending, wait))
		case e.Done > 0 && snapshot.Pending == 0:
			a.setStatus(statusPlain, "待同步操作已完成")
		case e.Done > 0:
			a.setStatus(statusPlain, fmt.Sprintf("已同步 %d 项操作，仍有 %d 项待同步", e.Done, snapshot.Pending))
		}
	})
}

func (a *app) retryQueue() {
	if a.disk == nil || a.Locked.Peek() {
		return
	}
	a.run("重试同步", true, func(ctx context.Context) (func(), error) {
		if err := a.outbox.RetryFailed(ctx); err != nil {
			return nil, err
		}
		return func() {
			a.setStatus(statusPlain, "正在重试待同步操作…")
			a.kickQueue()
		}, nil
	})
}

func (a *app) abandonQueue() {
	if a.disk == nil || a.Locked.Peek() {
		return
	}
	a.run("放弃未同步操作", true, func(ctx context.Context) (func(), error) {
		if err := a.outbox.AbandonFailed(ctx); err != nil {
			return nil, err
		}
		return func() {
			a.QueueFailed.Set(0)
			a.QueueReason.Set("")
			a.kickQueue()
			a.sync(false)
		}, nil
	})
}

func (a *app) retryArchive() {
	if a.Locked.Peek() || a.outbox == nil {
		return
	}
	a.run("归档", true, func(ctx context.Context) (func(), error) {
		if err := a.outbox.RetryArchive(ctx); err != nil {
			return nil, err
		}
		return func() { a.syncArchivePending() }, nil
	})
}

func (a *app) syncArchivePending() {
	if a.State == nil {
		return
	}
	a.Pending.Set(a.outbox != nil && a.outbox.HasPending())
}

func (a *app) setSeen(target key, seen bool) {
	if a.Locked.Peek() {
		return
	}
	b := *a.Box.Peek()
	s, ok := a.locate(target)
	if !ok || s.Seen == seen {
		return
	}
	a.queueMutation(b, s, mailcache.ActionSeen, strconv.FormatBool(seen), seen)
}

func (a *app) toggleSeen(target key) {
	if a.Locked.Peek() {
		return
	}
	s, ok := a.locate(target)
	if !ok {
		return
	}
	a.setSeen(target, !s.Seen)
}

func (a *app) setLabel(k key, label string, enabled bool) {
	if a.Locked.Peek() {
		return
	}
	b := *a.Box.Peek()
	s, ok := a.locate(k)
	if !ok || s.HasLabel(label) == enabled {
		return
	}
	action := mailcache.ActionAddLabel
	if !enabled {
		action = mailcache.ActionRemoveLabel
	}
	a.queueMutation(b, s, action, label, false)
}

// move queues an archive/trash or explicit destination move. An open compose
// window is independent and never blocks moving the original message.
func (a *app) move(target key, dest, role string) {
	if a.Locked.Peek() {
		return
	}
	b := *a.Box.Peek()
	if _, ok := a.locate(target); !ok {
		return
	}
	if role == "archive" && b.Account.Protocol() == mc.Gmail && b.Folder != "SPAM" && b.Folder != "TRASH" {
		a.setLabel(target, "INBOX", false)
		return
	}
	if role != "" {
		dest = mc.Special(b.Folders, role)
		if dest == "" {
			a.setStatus(statusPlain, "未识别目标文件夹，请手动选择移动位置")
			return
		}
	}
	if dest == "" {
		return
	}
	if dest == b.Folder {
		a.setStatus(statusPlain, "邮件已在目标文件夹中")
		return
	}
	a.queueMove(target, dest)
}

func (a *app) moveChosen(dest, role string) {
	a.move(a.Chosen.Peek(), dest, role)
}

func (a *app) queueMove(target key, dest string) {
	if a.Locked.Peek() {
		return
	}
	b := *a.Box.Peek()
	s, ok := a.locate(target)
	if !ok {
		return
	}
	a.queueMutation(b, s, mailcache.ActionMove, dest, false)
}

func (a *app) queueMutation(b mailbox, s mc.Summary, action, target string, seen bool) {
	if a.disk == nil {
		a.setStatus(statusPlain, "本地缓存不可用，无法保存待同步操作")
		return
	}
	k := b.Key(s)
	original := a.Chosen.Peek()
	a.run("更新邮件", true, func(ctx context.Context) (func(), error) {
		if err := a.outbox.Enqueue(ctx, b.Account, b.Folder, s, action, target); err != nil {
			return nil, err
		}
		snapshot, _ := a.snapshotQueue(ctx)
		return func() {
			next := *a.Box.Peek()
			at := next.Find(k)
			boxChanged := false
			if b.Account.Protocol() != mc.IMAP || s.IMAP != nil {
				for cached := range a.cache {
					if cached[0] == b.Account.ID && cached[1] != b.Folder {
						delete(a.cache, cached)
					}
				}
			}
			publishLabels := func() {
				if at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					next.Items[at].Labels = s.Labels
					next.Items[at].IMAP = s.IMAP
					boxChanged = true
				}
				a.searchReplace(k, s)
				a.updatePicked(k, func(p *mc.Summary) { p.Labels = s.Labels; p.IMAP = s.IMAP })
				if m := a.Message.Peek(); m != nil && next.Key(m.Summary) == k {
					cp := *m
					cp.Summary.Labels = s.Labels
					cp.Summary.IMAP = s.IMAP
					a.Message.Set(&cp)
				}
			}
			before := s
			if at >= 0 {
				before = next.Items[at]
			}
			switch action {
			case mailcache.ActionAddLabel, mailcache.ActionRemoveLabel:
				s.SetLabel(target, action == mailcache.ActionAddLabel)
				boxChanged = next.AdjustUnread(before, s, b.Folder)
				if action == mailcache.ActionRemoveLabel && target == b.Folder {
					if at >= 0 {
						next.Items = append([]mc.Summary(nil), next.Items...)
						next.Items = append(next.Items[:at], next.Items[at+1:]...)
						boxChanged = true
					}
					a.searchRemove(k)
					if original == k {
						a.Chosen.Set(key{})
						a.Message.Set(nil)
						a.Picked.Set(nil)
					}
					break
				}
				publishLabels()
			case mailcache.ActionSeen:
				boxChanged = a.applySeen(&next, k, before, seen)
			case mailcache.ActionMove:
				stays := s.IMAP != nil && s.ApplyIMAPMove(b.Folders, b.Folder, target) || b.Account.Protocol() == mc.Gmail && s.ApplyGmailMove(b.Folder, target)
				boxChanged = next.AdjustUnread(before, s, target)
				if stays {
					publishLabels()
					break
				}
				// The destination cache no longer reflects what the next open
				// should assume, even when the moved hit came from an old page.
				delete(a.cache, [2]string{next.Account.ID, target})
				if at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					next.Items = append(next.Items[:at], next.Items[at+1:]...)
					boxChanged = true
				}
				a.searchRemove(k)
				if original == k {
					a.Chosen.Set(key{})
					a.Message.Set(nil)
					a.Picked.Set(nil)
				}
			}
			if boxChanged {
				a.publish(&next)
			}
			a.applyQueueSnapshot(snapshot)
			a.setStatus(statusPlain, "已更新本地，等待同步")
			a.kickQueue()
			if cur := a.Chosen.Peek(); cur.UID != 0 && cur != original {
				a.read(cur)
			}
		}, nil
	})
}

func (a *app) applySeen(next *mailbox, k key, before mc.Summary, seen bool) bool {
	after := before
	after.Seen = seen
	changed := next.AdjustUnread(before, after, next.Folder)
	if at := next.Find(k); at >= 0 {
		next.Items = append([]mc.Summary(nil), next.Items...)
		next.Items[at].Seen = seen
		changed = true
	}
	a.searchSetSeen(k, seen)
	a.updatePicked(k, func(p *mc.Summary) { p.Seen = seen })
	if m := a.Message.Peek(); m != nil && next.Key(m.Summary) == k {
		cp := *m
		cp.Summary.Seen = seen
		a.Message.Set(&cp)
	}
	return changed
}
