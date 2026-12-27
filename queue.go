package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type queueSnapshot struct {
	pending, failed int
	reason          string
}

type queueFlushResult struct {
	accountID string
	err       error
}

type queueTarget struct {
	scope    string
	folder   string
	validity uint32
	uid      uint32
}

func (a *app) updateConfig(next mc.Config) {
	old := mc.Config{}
	if prev := a.queueCfg.Load(); prev != nil {
		old = *prev
	}
	a.config.Set(&next)
	cp := next
	a.queueCfg.Store(&cp)
	a.applyCacheLimits()
	if a.syncs != nil {
		a.syncs.configChanged(old, next)
	}
	if old.EffectiveSync().DraftDebounceMilliseconds != next.EffectiveSync().DraftDebounceMilliseconds {
		a.rescheduleDraftSaves()
	}
	a.kickQueue()
}

func (a *app) startQueueWorker() {
	a.queueOnce.Do(func() {
		a.queueStarted.Store(true)
		go func() {
			defer close(a.queueDone)
			for {
				select {
				case <-a.queueCtx.Done():
					return
				case <-a.queueWake:
					ctx, cancel := context.WithTimeout(a.queueCtx, 2*time.Minute)
					a.flushQueue(ctx)
					cancel()
				}
			}
		}()
	})
}

func (a *app) kickQueue() {
	if a.disk == nil || a.queueCtx.Err() != nil {
		return
	}
	a.startQueueWorker()
	select {
	case a.queueWake <- struct{}{}:
	default:
	}
}

func (a *app) stopQueue() {
	a.queueCancel()
	if a.queueStarted.Load() {
		<-a.queueDone
	}
}

func (a *app) flushQueue(ctx context.Context) {
	a.queueMu.Lock()
	defer a.queueMu.Unlock()
	a.flushQueueLocked(ctx)
}

func (a *app) flushQueueLocked(ctx context.Context) queueFlushResult {
	var result queueFlushResult
	if a.disk == nil {
		return result
	}
	cfg := mc.Config{}
	if p := a.queueCfg.Load(); p != nil {
		cfg = *p
	}
	ops, err := a.disk.Operations(ctx)
	if err != nil {
		if ctx.Err() == nil {
			result.err = fmt.Errorf("读取待同步操作失败 · %w", err)
		}
		return result
	}
	done := 0
	blocked := map[queueTarget]string{}
	for _, op := range ops {
		if ctx.Err() != nil {
			result.accountID, result.err = op.AccountID, ctx.Err()
			break
		}
		if op.Failed {
			continue
		}
		target := queueTarget{scope: op.Scope, folder: op.Folder, validity: op.Validity, uid: uint32(op.UID)}
		if earlier, ok := blocked[target]; ok {
			if err := a.disk.FailOperation(ctx, op, "前序操作未完成（"+earlier+"）"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			continue
		}
		ac, ok := accountByID(cfg.Accounts, op.AccountID)
		if !ok {
			if err := a.disk.FailOperation(ctx, op, "账户已被删除，无法同步此操作"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			blocked[target] = "账户已被删除，无法同步此操作"
			continue
		}
		if mailcache.Scope(ac) != op.Scope {
			if err := a.disk.FailOperation(ctx, op, "邮箱服务器或登录名已变更，无法确认原邮件"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			blocked[target] = "邮箱服务器或登录名已变更，无法确认原邮件"
			continue
		}
		err := a.applyOperation(ctx, ac, op)
		if err == nil {
			if ce := a.disk.CompleteOperation(ctx, op); ce != nil {
				result.accountID, result.err = op.AccountID, fmt.Errorf("保存已同步操作失败 · %w", ce)
				return result
			}
			done++
			continue
		}
		if ctx.Err() != nil {
			result.accountID, result.err = op.AccountID, ctx.Err()
			break
		}
		if mc.IsPermanent(err) {
			reason := queueFailureReason(err, op)
			if fe := a.disk.FailOperation(ctx, op, reason); fe != nil {
				result.accountID, result.err = op.AccountID, fmt.Errorf("记录未完成操作失败 · %w", fe)
				return result
			}
			blocked[target] = reason
			continue
		}
		result.accountID, result.err = op.AccountID, err
		break
	}
	if a.queueCtx.Err() != nil {
		return result
	}
	statsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	pending, failed, reason, statErr := a.disk.QueueStats(statsCtx)
	cancel()
	if statErr != nil {
		if result.err == nil {
			result.err = fmt.Errorf("读取待同步状态失败 · %w", statErr)
		}
		return result
	}
	a.postQueueState(queueSnapshot{pending: pending, failed: failed, reason: reason}, done, result.err)
	return result
}

func accountByID(accounts []mc.Account, id string) (mc.Account, bool) {
	for _, ac := range accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return mc.Account{}, false
}

func (a *app) applyOperation(ctx context.Context, ac mc.Account, op mailcache.Operation) error {
	s := mc.Summary{UID: op.UID, Validity: op.Validity}
	switch op.Action {
	case mailcache.ActionSeen:
		seen, err := strconv.ParseBool(op.Target)
		if err != nil {
			return &mc.PermanentError{Err: fmt.Errorf("已读状态目标无效：%q", op.Target)}
		}
		return a.client.SetSeen(ctx, ac, op.Folder, s, seen)
	case mailcache.ActionMove:
		return a.client.Move(ctx, ac, op.Folder, s, op.Target)
	default:
		return &mc.PermanentError{Err: fmt.Errorf("无法识别的待同步操作：%s", op.Action)}
	}
}

func queueFailureReason(err error, op mailcache.Operation) string {
	switch {
	case errors.Is(err, mc.ErrMailboxChanged):
		return fmt.Sprintf("文件夹「%s」已更新（UIDVALIDITY 已变化），请刷新后重试", op.Folder)
	case errors.Is(err, mc.ErrUnsupportedMove):
		return "服务器不支持安全移动（需要 MOVE 或 UIDPLUS）"
	case errors.Is(err, mc.ErrFolderMissing):
		return "目标文件夹不存在：" + op.Target
	case errors.Is(err, mc.ErrSourceFolderMissing):
		return "源文件夹不存在或已更名：" + op.Folder
	case errors.Is(err, mc.ErrAuthFailed):
		return "登录失败，请检查账户设置和授权码"
	case errors.Is(err, mc.ErrInvalidTarget):
		return "邮件标识或目标无效：" + err.Error()
	default:
		return "服务器拒绝操作 · " + err.Error()
	}
}

func (a *app) postQueueState(snapshot queueSnapshot, done int, transient error) {
	if a.win == nil || a.queueCtx.Err() != nil {
		return
	}
	wait := ""
	if transient != nil {
		wait = transient.Error()
	}
	a.win.Post(func() {
		if a.queueCtx.Err() != nil {
			return
		}
		a.queuePending.Set(snapshot.pending)
		a.queueFailed.Set(snapshot.failed)
		a.queueReason.Set(snapshot.reason)
		a.queueWait.Set(wait)
		switch {
		case snapshot.failed > 0:
			msg := "待同步操作未完成"
			if snapshot.reason != "" {
				msg += " · " + snapshot.reason
			}
			a.status.Set(msg)
		case transient != nil:
			a.status.Set(fmt.Sprintf("待同步 %d 项，稍后自动重试 · %s", snapshot.pending, wait))
		case done > 0 && snapshot.pending == 0:
			a.status.Set("待同步操作已完成")
		case done > 0:
			a.status.Set(fmt.Sprintf("已同步 %d 项操作，仍有 %d 项待同步", done, snapshot.pending))
		}
	})
}

func (a *app) snapshotQueue(ctx context.Context) (queueSnapshot, bool) {
	if a.disk == nil {
		return queueSnapshot{}, false
	}
	pending, failed, reason, err := a.disk.QueueStats(ctx)
	if err != nil {
		return queueSnapshot{}, false
	}
	return queueSnapshot{pending: pending, failed: failed, reason: reason}, true
}

func (a *app) applyQueueSnapshot(s queueSnapshot) {
	a.queuePending.Set(s.pending)
	a.queueFailed.Set(s.failed)
	a.queueReason.Set(s.reason)
	a.queueWait.Set("")
}

func (a *app) loadQueueState() {
	if a.disk == nil {
		return
	}
	if s, ok := a.snapshotQueue(context.Background()); ok {
		a.applyQueueSnapshot(s)
	}
}

func (a *app) retryQueue() {
	if a.disk == nil || a.locked.Peek() {
		return
	}
	a.run("重试同步", true, func(ctx context.Context) (func(), error) {
		if err := a.disk.RetryFailed(ctx); err != nil {
			return nil, err
		}
		return func() {
			a.status.Set("正在重试待同步操作…")
			a.kickQueue()
		}, nil
	})
}

func (a *app) abandonQueue() {
	if a.disk == nil || a.locked.Peek() {
		return
	}
	a.run("放弃未同步操作", true, func(ctx context.Context) (func(), error) {
		if err := a.disk.AbandonFailed(ctx); err != nil {
			return nil, err
		}
		return func() {
			a.queueFailed.Set(0)
			a.queueReason.Set("")
			a.kickQueue()
			a.sync(false)
		}, nil
	})
}

func (a *app) setSeen(target key, seen bool) {
	if a.locked.Peek() {
		return
	}
	b := *a.box.Peek()
	s, ok := a.locate(target)
	if !ok || s.Seen == seen {
		return
	}
	a.queueMutation(b, s, mailcache.ActionSeen, strconv.FormatBool(seen), seen)
}

func (a *app) toggleSeen(target key) {
	if a.locked.Peek() {
		return
	}
	s, ok := a.locate(target)
	if !ok {
		return
	}
	a.setSeen(target, !s.Seen)
}

// move queues an archive/trash or explicit destination move. A dirty inline
// reply on the moved message asks for confirmation before the intent is saved.
func (a *app) move(target key, dest, role string) {
	if a.locked.Peek() {
		return
	}
	b := *a.box.Peek()
	if _, ok := a.locate(target); !ok {
		return
	}
	if role != "" {
		dest = mc.Special(b.Folders, role)
		if dest == "" {
			a.status.Set("未识别目标文件夹，请手动选择移动位置")
			return
		}
	}
	if dest == "" {
		return
	}
	if dest == b.Folder {
		a.status.Set("邮件已在目标文件夹中")
		return
	}
	if inline := a.inline.Peek(); inline != nil && inline.target == target {
		a.askDiscardInline(func() { a.queueMove(target, dest) })
		return
	}
	a.queueMove(target, dest)
}

func (a *app) moveChosen(dest, role string) {
	a.move(a.chosen.Peek(), dest, role)
}

func (a *app) queueMove(target key, dest string) {
	if a.locked.Peek() {
		return
	}
	b := *a.box.Peek()
	s, ok := a.locate(target)
	if !ok {
		return
	}
	a.queueMutation(b, s, mailcache.ActionMove, dest, false)
}

func (a *app) queueMutation(b mailbox, s mc.Summary, action, target string, seen bool) {
	if a.disk == nil {
		a.status.Set("本地缓存不可用，无法保存待同步操作")
		return
	}
	k := b.key(s)
	original := a.chosen.Peek()
	a.run("更新邮件", true, func(ctx context.Context) (func(), error) {
		if _, err := a.disk.EnqueueOperation(ctx, b.Account, b.Folder, s, action, target); err != nil {
			return nil, err
		}
		snapshot, _ := a.snapshotQueue(ctx)
		return func() {
			next := *a.box.Peek()
			at := next.find(k)
			boxChanged := false
			switch action {
			case mailcache.ActionSeen:
				if at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					if next.Items[at].Seen != seen {
						if seen {
							next.adjustUnread(next.Folder, -1)
						} else {
							next.adjustUnread(next.Folder, 1)
						}
						next.Items[at].Seen = seen
					}
					boxChanged = true
				}
				a.searchSetSeen(k, seen)
				a.updatePicked(k, func(p *mc.Summary) { p.Seen = seen })
				if m := a.message.Peek(); m != nil && next.key(m.Summary) == k {
					cp := *m
					cp.Summary.Seen = seen
					a.message.Set(&cp)
				}
			case mailcache.ActionMove:
				// The destination cache no longer reflects what the next open
				// should assume, even when the moved hit came from an old page.
				delete(a.cache, [2]string{next.Account.ID, target})
				if at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					if !next.Items[at].Seen {
						next.adjustUnread(next.Folder, -1)
						next.adjustUnread(target, 1)
					}
					next.Items = append(next.Items[:at], next.Items[at+1:]...)
					boxChanged = true
				}
				a.searchRemove(k)
				if original == k {
					a.chosen.Set(key{})
					a.message.Set(nil)
					a.picked.Set(nil)
				}
			}
			if boxChanged {
				a.publish(&next)
			}
			a.applyQueueSnapshot(snapshot)
			a.status.Set("已更新本地，等待同步")
			a.kickQueue()
			if cur := a.chosen.Peek(); cur.UID != 0 && cur != original {
				a.read(cur)
			}
		}, nil
	})
}
