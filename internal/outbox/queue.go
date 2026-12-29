package outbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Options supplies the dynamic dependencies of the outbox. Cache and Client
// are providers so a window can run before the cache opens or after its
// authenticated client configuration changes. Events are plain typed values;
// consumers marshal them to whatever UI or logging thread they use.
type Options struct {
	Cache  func() *mailcache.Cache
	Client func() mc.Client
	Config mc.Config
	Events func(Event)
}

// Service owns offline operation replay, SMTP acceptance with queued sent
// archival, and retry of copies waiting for an archive folder.
type Service struct {
	cache  func() *mailcache.Cache
	client func() mc.Client
	events func(Event)
	cfg    atomic.Pointer[mc.Config]

	mu sync.Mutex // serializes replay with mailsync's cache commit

	ctx       context.Context
	cancel    context.CancelFunc
	wake      chan struct{}
	done      chan struct{}
	startOnce sync.Once
	started   atomic.Bool

	pendingMu sync.Mutex
	pending   []*PendingArchive // top of stack is the last element
}

func New(opts Options) *Service {
	cfg := opts.Config
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		cache: opts.Cache, client: opts.Client, events: opts.Events,
		ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	s.cfg.Store(&cfg)
	return s
}

func (s *Service) configNow() *mc.Config {
	if s == nil {
		return nil
	}
	return s.cfg.Load()
}

func (s *Service) cacheNow() *mailcache.Cache {
	if s == nil || s.cache == nil {
		return nil
	}
	return s.cache()
}

func (s *Service) clientNow() mc.Client {
	if s == nil || s.client == nil {
		return mc.Client{}
	}
	return s.client()
}

// UpdateConfig replaces the configuration used for future replays and sends.
// Replay already in flight finishes against its captured operation list.
func (s *Service) UpdateConfig(next mc.Config) {
	if s == nil {
		return
	}
	cp := next
	s.cfg.Store(&cp)
}

func (s *Service) emit(ev Event) {
	if s == nil || s.events == nil {
		return
	}
	s.events(ev)
}

// Stopped reports whether the outbox worker context has been cancelled.
func (s *Service) Stopped() bool {
	return s == nil || s.ctx.Err() != nil
}

// StartQueueWorker starts the background replay loop if it has not run yet.
func (s *Service) StartQueueWorker() {
	if s == nil {
		return
	}
	s.startOnce.Do(func() {
		s.started.Store(true)
		go func() {
			defer close(s.done)
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-s.wake:
					ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
					s.Flush(ctx)
					cancel()
				}
			}
		}()
	})
}

// Kick wakes background replay. It does nothing without a usable cache or
// after shutdown.
func (s *Service) Kick() {
	if s == nil || s.cacheNow() == nil || s.ctx.Err() != nil {
		return
	}
	s.StartQueueWorker()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Stop() {
	if s == nil {
		return
	}
	s.cancel()
	if s.started.Load() {
		<-s.done
	}
}

// Flush replays pending operations once, serialized with folder sync commits.
func (s *Service) Flush(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushQueueLocked(ctx)
}

// FlushExclusive holds the replay lock, flushes pending operations, then calls
// next before releasing the lock. A folder sync uses this to prevent an older
// remote snapshot from overwriting local intents during reconciliation.
func (s *Service) FlushExclusive(ctx context.Context, next func(accountID string, blocked error) error) error {
	if s == nil {
		if next == nil {
			return nil
		}
		return next("", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res := s.flushQueueLocked(ctx)
	if next == nil {
		return nil
	}
	return next(res.accountID, res.err)
}

type flushResult struct {
	accountID string
	err       error
}

func (s *Service) flushQueueLocked(ctx context.Context) flushResult {
	var result flushResult
	cache := s.cacheNow()
	if cache == nil {
		return result
	}
	cfg := mc.Config{}
	if p := s.configNow(); p != nil {
		cfg = *p
	}
	ops, err := cache.Operations(ctx)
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
		ac, found := accountByID(cfg.Accounts, op.AccountID)
		target := operationTarget(op, found && ac.Protocol() == mc.Gmail)
		if op.Failed {
			// Preserve the first failure, including across restarts. Later
			// blocked rows already include its reason.
			if _, exists := blocked[target]; !exists {
				blocked[target] = op.Reason
			}
			continue
		}
		if earlier, ok := blocked[target]; ok {
			if err := cache.FailOperation(ctx, op, "前序操作未完成（"+earlier+"）"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			continue
		}
		if !found {
			if err := cache.FailOperation(ctx, op, "账户已被删除，无法同步此操作"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			blocked[target] = "账户已被删除，无法同步此操作"
			continue
		}
		if mailcache.Scope(ac) != op.Scope {
			if err := cache.FailOperation(ctx, op, "邮箱服务器或登录名已变更，无法确认原邮件"); err != nil {
				result.accountID, result.err = op.AccountID, err
				return result
			}
			blocked[target] = "邮箱服务器或登录名已变更，无法确认原邮件"
			continue
		}
		err := s.applyOperation(ctx, ac, op)
		if err == nil {
			if ce := cache.CompleteOperation(ctx, op); ce != nil {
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
			if fe := cache.FailOperation(ctx, op, reason); fe != nil {
				result.accountID, result.err = op.AccountID, fmt.Errorf("记录未完成操作失败 · %w", fe)
				return result
			}
			blocked[target] = reason
			continue
		}
		result.accountID, result.err = op.AccountID, err
		break
	}
	if s.ctx.Err() != nil {
		return result
	}
	statsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	pending, failed, reason, statErr := cache.QueueStats(statsCtx)
	cancel()
	if statErr != nil {
		if result.err == nil {
			result.err = fmt.Errorf("读取待同步状态失败 · %w", statErr)
		}
		return result
	}
	s.emit(QueueStateEvent{
		Snapshot: Snapshot{Pending: pending, Failed: failed, Reason: reason},
		Done:     done, Transient: result.err,
	})
	return result
}

func (s *Service) applyOperation(ctx context.Context, ac mc.Account, op mailcache.Operation) error {
	x := mc.Summary{UID: op.UID, Validity: op.Validity, RemoteID: op.IMAPRemote}
	switch op.Action {
	case mailcache.ActionAddLabel, mailcache.ActionRemoveLabel:
		editor, ok := s.clientNow().Backend(ac).(mc.LabelEditor)
		if !ok {
			return &mc.PermanentError{Err: mc.ErrInvalidTarget}
		}
		return editor.SetLabel(ctx, x, op.Target, op.Action == mailcache.ActionAddLabel)
	case mailcache.ActionSeen:
		seen, err := strconv.ParseBool(op.Target)
		if err != nil {
			return &mc.PermanentError{Err: fmt.Errorf("已读状态目标无效：%q", op.Target)}
		}
		return s.clientNow().SetSeen(ctx, ac, op.Folder, x, seen)
	case mailcache.ActionMove:
		return s.clientNow().Move(ctx, ac, op.Folder, x, op.Target)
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

type queueTarget struct {
	scope    string
	folder   string
	validity uint32
	uid      uint32
	remote   string
}

func operationTarget(op mailcache.Operation, gmailAPI bool) queueTarget {
	// A Gmail message may be edited through several labels. The IMAP
	// extension stores its provider ID; the API uses a shared local key.
	if op.IMAPRemote != "" {
		return queueTarget{scope: op.Scope, remote: op.IMAPRemote}
	}
	target := queueTarget{scope: op.Scope, validity: op.Validity, uid: uint32(op.UID)}
	if !gmailAPI {
		target.folder = op.Folder
	}
	return target
}

// Enqueue persists an offline operation in the same transaction that updates
// the cached summary. Callers may then update their local view optimistically.
func (s *Service) Enqueue(ctx context.Context, ac mc.Account, folder string, summary mc.Summary, action, target string) error {
	cache := s.cacheNow()
	if cache == nil {
		return errors.New("本地缓存不可用")
	}
	_, err := cache.EnqueueOperation(ctx, ac, folder, summary, action, target)
	return err
}

// Snapshot reads the queue counts without modifying queue state.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, bool) {
	cache := s.cacheNow()
	if cache == nil {
		return Snapshot{}, false
	}
	pending, failed, reason, err := cache.QueueStats(ctx)
	if err != nil {
		return Snapshot{}, false
	}
	return Snapshot{Pending: pending, Failed: failed, Reason: reason}, true
}

func (s *Service) RetryFailed(ctx context.Context) error {
	cache := s.cacheNow()
	if cache == nil {
		return errors.New("本地缓存不可用")
	}
	return cache.RetryFailed(ctx)
}

func (s *Service) AbandonFailed(ctx context.Context) error {
	cache := s.cacheNow()
	if cache == nil {
		return errors.New("本地缓存不可用")
	}
	return cache.AbandonFailed(ctx)
}

func accountByID(accounts []mc.Account, id string) (mc.Account, bool) {
	for _, ac := range accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return mc.Account{}, false
}

func senderByID(cfg mc.Config, ac mc.Account, id string) (mc.Identity, bool) {
	for _, i := range cfg.Senders(ac) {
		if i.ID == id {
			return i, true
		}
	}
	return mc.Identity{}, false
}
