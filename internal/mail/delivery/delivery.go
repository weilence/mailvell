package delivery

import (
	"context"
	"errors"
	"sync"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
)

// Service coordinates submission and sent-copy archival. The application
// supplies the current cache and client after startup.
type Service struct {
	cache     func() *storage.Cache
	client    func() mc.Client
	pendingMu sync.Mutex
	pending   []*PendingArchive
}

func New(cache func() *storage.Cache, client func() mc.Client) *Service {
	return &Service{cache: cache, client: client}
}

// PendingArchive is an accepted message awaiting archival by its mailbox.
// Raw is set only when the copy could not be
// persisted and is therefore valid for this process only.
type PendingArchive struct {
	ID       string
	Account  account.Account
	Identity account.Identity
	Raw      []byte
}

// HasPendingFor includes session-only copies that could not be persisted.
func (s *Service) HasPendingFor(accountID string) bool {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for _, p := range s.pending {
		if p.Account.ID == accountID {
			return true
		}
	}
	return false
}

// Result is the result of submission plus the first archive attempt.
// ID identifies a durable pending copy; Raw is the sent MIME message.
type Result struct {
	ID         string
	Raw        []byte
	ArchiveErr error
}

// Deliver submits a draft once, queues a durable archive copy when possible,
// then tries to append it to the sent folder. A failed append retains the copy
// without another SMTP submission.
func (s *Service) Deliver(ctx context.Context, ac account.Account, i account.Identity, d mail.Draft) (Result, error) {
	client := s.client()
	result, err := client.Deliver(ctx, ac, i, d)
	if err != nil {
		return Result{}, err
	}
	if !result.Accepted {
		return Result{}, errors.New("SMTP 未接受邮件")
	}
	if len(result.Raw) == 0 {
		return Result{}, nil
	}
	raw := result.Raw
	id := ""
	cache := s.cache()
	if cache != nil {
		id, _ = cache.QueueSent(context.WithoutCancel(ctx), ac, i, raw)
	}
	archiveErr := client.ArchiveSent(ctx, ac, i, raw)
	if archiveErr == nil && id != "" && cache != nil {
		archiveErr = cache.FinishSent(context.WithoutCancel(ctx), id)
	}
	return Result{ID: id, Raw: raw, ArchiveErr: archiveErr}, nil
}

// RecordArchiveFailure retains a sent copy after a failed archive append. The
// raw MIME bytes are held only when no durable pending copy exists, so a
// restart can retry durable copies without re-sending through SMTP.
func (s *Service) RecordArchiveFailure(id string, ac account.Account, i account.Identity, raw []byte) {
	pending := &PendingArchive{ID: id, Account: ac, Identity: i}
	if id == "" {
		pending.Raw = raw
	}
	s.pushPending(pending)
}

// RestorePending loads durable sent copies that still need an archive append.
// The most recently stored pending copy is exposed at the top of the stack.
func (s *Service) RestorePending(ctx context.Context, cfg mc.Config) error {
	cache := s.cache()
	if cache == nil {
		return nil
	}
	items, err := cache.PendingSent(ctx, cfg)
	if err != nil {
		return err
	}
	s.RestoreItems(items)
	return nil
}

// RestoreItems installs the startup snapshot without reading disk on the UI thread.
func (s *Service) RestoreItems(items []storage.Pending) {
	s.pendingMu.Lock()
	for _, p := range items {
		s.pending = append(s.pending, &PendingArchive{
			ID: p.ID, Account: p.Account, Identity: p.Identity,
		})
	}
	s.pendingMu.Unlock()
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
func (s *Service) RetryArchive(ctx context.Context, cfg mc.Config) error {
	target := s.topArchive()
	if target == nil {
		return nil
	}
	ac, ok := cfg.AccountByID(target.Account.ID)
	if !ok || !storage.SameSentMailbox(target.Account, ac) {
		return errors.New("原邮箱已删除或变更，请恢复原邮箱设置后重试归档")
	}
	i, ok := cfg.SenderByID(ac, target.Identity.ID)
	if !ok {
		return errors.New("原发件身份不存在，已保留待归档副本")
	}
	raw := target.Raw
	cache := s.cache()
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
	if err := s.client().SaveSent(ctx, ac, i, raw); err != nil {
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
