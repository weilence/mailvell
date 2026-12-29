package outbox

import (
	"context"
	"errors"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// PendingArchive is a message already accepted by SMTP whose local archive
// copy still needs an IMAP append. Raw is set only when the copy could not be
// persisted and is therefore valid for this process only.
type PendingArchive struct {
	ID       string
	Account  mc.Account
	Identity mc.Identity
	Raw      []byte
}

// CheckProtocolSwitch includes archives that could not be written to disk.
func (s *Service) CheckProtocolSwitch(ctx context.Context, ac mc.Account) error {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for _, p := range s.pending {
		if p.Account.ID == ac.ID {
			return errors.New("请先完成此邮箱的待归档任务，再切换连接方式")
		}
	}
	if cache := s.cacheNow(); cache != nil {
		pending, err := cache.HasPendingWork(ctx, ac)
		if err != nil {
			return errors.New("无法检查待同步和待归档任务，请稍后重试")
		}
		if pending {
			return errors.New("请先处理此邮箱的待同步、失败或待归档任务，再切换连接方式")
		}
	}
	return nil
}

// Delivery is the result of SMTP acceptance plus the first archive attempt.
// ID identifies a durable pending copy; Raw is the sent MIME message.
type Delivery struct {
	ID         string
	Raw        []byte
	ArchiveErr error
}

// Deliver submits a draft once, queues a durable archive copy when possible,
// then tries to append it to the sent folder. A failed append retains the copy
// without another SMTP submission.
func (s *Service) Deliver(ctx context.Context, ac mc.Account, i mc.Identity, d mc.Draft) (Delivery, error) {
	result, err := s.clientNow().Deliver(ctx, ac, i, d)
	if err != nil {
		return Delivery{}, err
	}
	if !result.Accepted {
		return Delivery{}, errors.New("SMTP 未接受邮件")
	}
	if len(result.Raw) == 0 {
		return Delivery{}, nil
	}
	raw := result.Raw
	id := ""
	cache := s.cacheNow()
	if cache != nil {
		id, _ = cache.QueueSent(context.WithoutCancel(ctx), ac, i, raw)
	}
	archiveErr := s.clientNow().ArchiveSent(ctx, ac, i, raw)
	if archiveErr == nil && id != "" && cache != nil {
		archiveErr = cache.FinishSent(context.WithoutCancel(ctx), id)
	}
	return Delivery{ID: id, Raw: raw, ArchiveErr: archiveErr}, nil
}

// RecordArchiveFailure retains a sent copy after a failed archive append. The
// raw MIME bytes are held only when no durable pending copy exists, so a
// restart can retry durable copies without re-sending through SMTP.
func (s *Service) RecordArchiveFailure(id string, ac mc.Account, i mc.Identity, raw []byte) {
	pending := &PendingArchive{ID: id, Account: ac, Identity: i}
	if id == "" {
		pending.Raw = raw
	}
	s.pushPending(pending)
}

// RestorePending loads durable sent copies that still need an archive append.
// The most recently stored pending copy is exposed at the top of the stack.
func (s *Service) RestorePending(ctx context.Context) error {
	cache := s.cacheNow()
	if cache == nil {
		return nil
	}
	cfg := mc.Config{}
	if current := s.configNow(); current != nil {
		cfg = *current
	}
	items, err := cache.PendingSent(ctx, cfg)
	if err != nil {
		return err
	}
	s.pendingMu.Lock()
	for _, p := range items {
		s.pending = append(s.pending, &PendingArchive{
			ID: p.ID, Account: p.Account, Identity: p.Identity,
		})
	}
	s.pendingMu.Unlock()
	return nil
}

func (s *Service) pushPending(p *PendingArchive) {
	if s == nil || p == nil {
		return
	}
	s.pendingMu.Lock()
	s.pending = append(s.pending, p)
	s.pendingMu.Unlock()
}

func (s *Service) topArchive() *PendingArchive {
	if s == nil {
		return nil
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if len(s.pending) == 0 {
		return nil
	}
	return s.pending[len(s.pending)-1]
}

func (s *Service) popArchive(target *PendingArchive) {
	if s == nil || target == nil {
		return
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for i := len(s.pending) - 1; i >= 0; i-- {
		if s.pending[i] == target {
			s.pending = append(s.pending[:i], s.pending[i+1:]...)
			return
		}
	}
}

// HasPending reports whether any accepted message is still waiting to be
// archived.
func (s *Service) HasPending() bool {
	return s.topArchive() != nil
}

// Pending returns a snapshot of the current archive-retry job, or nil.
func (s *Service) Pending() *PendingArchive {
	top := s.topArchive()
	if top == nil {
		return nil
	}
	cp := *top
	return &cp
}

// RetryArchive retries only the archive append of the pending sent copy. It
// resolves the latest matching account and identity from configuration and
// removes the job only after a successful append.
func (s *Service) RetryArchive(ctx context.Context) error {
	target := s.topArchive()
	if target == nil {
		return nil
	}
	cfg := s.configNow()
	if cfg == nil {
		return errors.New("无法读取邮箱配置，已保留待归档副本")
	}
	ac, ok := accountByID(cfg.Accounts, target.Account.ID)
	if !ok || !mailcache.SameSentMailbox(target.Account, ac) {
		return errors.New("原邮箱已删除或变更，请恢复原邮箱设置后重试归档")
	}
	i, ok := senderByID(*cfg, ac, target.Identity.ID)
	if !ok {
		return errors.New("原发件身份不存在，已保留待归档副本")
	}
	raw := target.Raw
	cache := s.cacheNow()
	if target.ID != "" {
		if cache == nil {
			return errors.New("本地缓存不可用")
		}
		var err error
		raw, err = cache.SentBytes(ctx, target.ID, ac, i)
		if err != nil {
			return err
		}
	}
	if err := s.clientNow().SaveSent(ctx, ac, i, raw); err != nil {
		return err
	}
	if target.ID != "" {
		if err := cache.FinishSent(context.WithoutCancel(ctx), target.ID); err != nil {
			return err
		}
	}
	s.popArchive(target)
	return nil
}
