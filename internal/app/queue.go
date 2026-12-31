package app

import (
	"context"
	"fmt"
	"strconv"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/operations"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
)

func (a *app) updateConfig(next mc.Config) {
	old := mc.Config{}
	if prev := a.Config.Peek(); prev != nil {
		old = *prev
	}
	if a.RefreshRequest.Peek() != 0 {
		current := a.Box.Peek().Account
		if updated, ok := next.AccountByID(current.ID); !ok ||
			current.Grant != updated.Grant || storage.Scope(current) != storage.Scope(updated) {
			a.RefreshRequest.Set(0)
		}
	}
	// A removed mailbox can unmount the whole reading pane. Hand off an
	// edited draft before that happens, including when it was the last account.
	if d := a.InlineDraft.Peek(); d != nil && !d.Form.Sending.Peek() {
		before, _ := old.AccountByID(d.Target.Box)
		if after, ok := next.AccountByID(d.Target.Box); !ok || storage.Scope(before) != storage.Scope(after) {
			d.Leave()
		}
	}
	for _, c := range a.composers {
		if !c.parked {
			continue
		}
		if ac, ok := next.AccountByID(c.Target.Box); !ok || storage.Scope(ac) != c.source.Scope {
			c.popOut()
		}
	}
	if pins := a.Pinned.Peek(); len(pins) > 0 {
		a.setPinnedFolders(pins, mailboxScopes(next.Accounts))
	}
	a.Config.Set(&next)
	if a.operations != nil {
		a.operations.UpdateConfig(next)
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
	if a.operations != nil {
		a.operations.Kick()
	}
}

func (a *app) snapshotQueue(ctx context.Context) (operations.Snapshot, bool) {
	if a.disk == nil || a.operations == nil {
		return operations.Snapshot{}, false
	}
	return a.operations.Snapshot(ctx)
}

func (a *app) applyQueueSnapshot(s operations.Snapshot) {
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

func (a *app) postQueueState(e operations.QueueStateEvent) {
	if a.Win == nil || a.operations == nil || a.operations.Stopped() {
		return
	}
	wait := ""
	if e.Transient != nil {
		wait = e.Transient.Error()
	}
	a.Win.Post(func() {
		if a.operations.Stopped() {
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
		if err := a.operations.RetryFailed(ctx); err != nil {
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
		if err := a.operations.AbandonFailed(ctx); err != nil {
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

func (a *app) setSeen(target key, seen bool) {
	if a.Locked.Peek() {
		return
	}
	b := *a.Box.Peek()
	s, ok := a.locate(target)
	if !ok || s.Seen == seen {
		return
	}
	a.queueMutation(b, s, storage.ActionSeen, strconv.FormatBool(seen), seen)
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
	action := storage.ActionAddLabel
	if !enabled {
		action = storage.ActionRemoveLabel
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
	if role == "archive" && b.Account.Protocol() == account.Gmail && b.Folder != "SPAM" && b.Folder != "TRASH" {
		a.setLabel(target, "INBOX", false)
		return
	}
	if role != "" {
		dest = protocol.Special(b.Folders, role)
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
	a.queueMutation(b, s, storage.ActionMove, dest, false)
}

func (a *app) queueMutation(b mailbox, s mail.Summary, action, target string, seen bool) {
	if a.disk == nil {
		a.setStatus(statusPlain, "本地缓存不可用，无法保存待同步操作")
		return
	}
	k := b.Key(s)
	original := a.Chosen.Peek()
	a.run("更新邮件", true, func(ctx context.Context) (func(), error) {
		if err := a.operations.Enqueue(ctx, b.Account, b.Folder, s, action, target); err != nil {
			return nil, err
		}
		snapshot, _ := a.snapshotQueue(ctx)
		return func() {
			next := *a.Box.Peek()
			at := next.Find(k)
			boxChanged := false
			if b.Account.Protocol() != account.IMAP || s.IMAP != nil {
				for cached := range a.cache {
					if cached[0] == b.Account.ID && cached[1] != b.Folder {
						delete(a.cache, cached)
					}
				}
			}
			publishLabels := func() {
				if at >= 0 {
					next.Items = append([]mail.Summary(nil), next.Items...)
					next.Items[at].Labels = s.Labels
					next.Items[at].IMAP = s.IMAP
					boxChanged = true
				}
				a.searchReplace(k, s)
				a.updatePicked(k, func(p *mail.Summary) { p.Labels = s.Labels; p.IMAP = s.IMAP })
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
			case storage.ActionAddLabel, storage.ActionRemoveLabel:
				s.SetLabel(target, action == storage.ActionAddLabel)
				boxChanged = next.AdjustUnread(before, s, b.Folder)
				if action == storage.ActionRemoveLabel && target == b.Folder {
					if at >= 0 {
						next.Items = append([]mail.Summary(nil), next.Items...)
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
			case storage.ActionSeen:
				boxChanged = a.applySeen(&next, k, before, seen)
			case storage.ActionMove:
				stays := s.IMAP != nil && s.ApplyIMAPMove(b.Folders, b.Folder, target) || b.Account.Protocol() == account.Gmail && s.ApplyGmailMove(b.Folder, target)
				boxChanged = next.AdjustUnread(before, s, target)
				if stays {
					publishLabels()
					break
				}
				// The destination cache no longer reflects what the next open
				// should assume, even when the moved hit came from an old page.
				delete(a.cache, [2]string{next.Account.ID, target})
				if at >= 0 {
					next.Items = append([]mail.Summary(nil), next.Items...)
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

func (a *app) applySeen(next *mailbox, k key, before mail.Summary, seen bool) bool {
	after := before
	after.Seen = seen
	changed := next.AdjustUnread(before, after, next.Folder)
	if at := next.Find(k); at >= 0 {
		next.Items = append([]mail.Summary(nil), next.Items...)
		next.Items[at].Seen = seen
		changed = true
	}
	a.searchSetSeen(k, seen)
	a.updateSelectedSeen(next, k, seen)
	return changed
}

func (a *app) updateSelectedSeen(next *mailbox, k key, seen bool) {
	a.updatePicked(k, func(p *mail.Summary) { p.Seen = seen })
	if m := a.Message.Peek(); m != nil && next.Key(m.Summary) == k {
		cp := *m
		cp.Summary.Seen = seen
		a.Message.Set(&cp)
	}
}

// markMany is scoped to the loaded folder. Resolve identities again at click
// time and apply a single immutable list snapshot after the local commit.
func (a *app) markMany(keys []key, seen bool, done func()) {
	if a.Locked.Peek() || a.Search.Peek() != nil {
		return
	}
	if a.disk == nil {
		a.setStatus(statusPlain, "本地缓存不可用，无法保存待同步操作")
		return
	}
	b := a.Box.Peek()
	wanted := make(map[key]bool, len(keys))
	for _, k := range keys {
		wanted[k] = true
	}
	var changed []mail.Summary
	for _, item := range b.Items {
		if k := b.Key(item); wanted[k] {
			delete(wanted, k)
			if item.Seen != seen {
				changed = append(changed, item)
			}
		}
	}
	if len(wanted) > 0 {
		a.setStatus(statusPlain, "列表已更新，请重新选择邮件")
		return
	}
	if len(changed) == 0 {
		done()
		return
	}
	a.run("更新所选邮件", true, func(ctx context.Context) (func(), error) {
		if err := a.operations.EnqueueSeen(ctx, b.Account, b.Folder, changed, seen); err != nil {
			return nil, err
		}
		snapshot, _ := a.snapshotQueue(ctx)
		return func() {
			next := *a.Box.Peek()
			for _, item := range changed {
				wanted[b.Key(item)] = true
			}
			next.Items = append([]mail.Summary(nil), next.Items...)
			for i, item := range next.Items {
				k := next.Key(item)
				if !wanted[k] || item.Seen == seen {
					continue
				}
				next.Items[i].Seen = seen
				next.AdjustUnread(item, next.Items[i], next.Folder)
				a.updateSelectedSeen(&next, k, seen)
			}
			if b.Account.Protocol() != account.IMAP || changed[0].IMAP != nil {
				for cached := range a.cache {
					if cached[0] == b.Account.ID && cached[1] != b.Folder {
						delete(a.cache, cached)
					}
				}
			}
			a.publish(&next)
			a.applyQueueSnapshot(snapshot)
			a.kickQueue()
			done()
			a.setStatus(statusPlain, fmt.Sprintf("已在本地更新 %d 封邮件", len(changed)))
		}, nil
	})
}
