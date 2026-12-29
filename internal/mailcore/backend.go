package mailcore

import (
	"context"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

func IdleRejected(err error) bool {
	var rejection *imap.Error
	return errors.As(err, &rejection)
}

// RemoteIDs projects opaque provider IDs into the local numeric row keys
// used by the offline queue and UI. The projection must survive row removal.
type RemoteIDs interface {
	LocalID(context.Context, account.Account, string) (uint32, error)
	RemoteID(context.Context, account.Account, uint32) (string, error)
}

// Backend owns the default submission route and the mailbox. Independent
// sender identities always submit over SMTP, then archive via the mailbox.
type Backend interface {
	Open(context.Context) (MailboxSession, error)
	Raw(context.Context, string, mail.Summary) ([]byte, error)
	Seen(context.Context, string, mail.Summary, bool) error
	Move(context.Context, string, mail.Summary, string) error
	Submit(context.Context, account.Identity, mail.Draft) (Delivery, error)
	Archive(context.Context, account.Identity, []byte, bool) error
}

type LabelEditor interface {
	SetLabel(context.Context, mail.Summary, string, bool) error
}

// RemoteSearcher is opt-in. Typing in the search box never sends a query.
type RemoteSearcher interface {
	Search(context.Context, string, string) (FolderPage, error)
}

type PageRequest struct {
	Cursor        string // Account baseline already reconciled before listing another label.
	Offset, Limit uint32
	Token         string
}

type MailboxSession interface {
	Close() error
	Folders(context.Context) ([]mail.Folder, error)
	Page(context.Context, string, PageRequest) (FolderPage, error)
	Sync(context.Context, string, SyncState, uint32) (SyncChanges, error)
	ReadMessages(context.Context, string, []mail.Summary, func(mail.Summary, mail.Message, error)) error
	PrefetchWithYield(context.Context, string, []mail.Summary, func(mail.Summary, []byte) error, func() bool) error
}

// Optional capabilities keep IMAP-specific probes and IDLE out of API adapters.
type StatusSession interface {
	SupportsCondStore() bool
	Status(context.Context, string) (FolderStatus, error)
	FoldersWithStatus(context.Context) ([]mail.Folder, map[string]FolderStatus, bool, error)
}
type IdleSession interface {
	SupportsIdle() bool
	Selected() string
	SelectReadOnly(context.Context, string) error
	Idle(context.Context, <-chan struct{}, time.Duration) (bool, error)
	TakePendingEvent() bool
}

func (c Client) Backend(a account.Account) Backend {
	if a.Protocol() == account.Gmail {
		return &gmailBackend{client: c, account: a}
	}
	return imapBackend{c, a}
}

type imapBackend struct {
	c Client
	a account.Account
}

func (b imapBackend) Open(ctx context.Context) (MailboxSession, error) {
	return b.c.NewSession(ctx, b.a)
}
func (b imapBackend) Raw(ctx context.Context, f string, s mail.Summary) ([]byte, error) {
	return b.c.imapRaw(ctx, b.a, f, s)
}
func (b imapBackend) Seen(ctx context.Context, f string, s mail.Summary, v bool) error {
	return b.c.imapSeen(ctx, b.a, f, s, v)
}
func (b imapBackend) Move(ctx context.Context, f string, s mail.Summary, d string) error {
	return b.c.imapMove(ctx, b.a, f, s, d)
}
func (b imapBackend) Submit(ctx context.Context, i account.Identity, d mail.Draft) (Delivery, error) {
	return b.c.smtpDeliver(ctx, b.a, i, d)
}
func (b imapBackend) Archive(ctx context.Context, i account.Identity, raw []byte, retry bool) error {
	return b.c.appendSent(ctx, b.a, i, raw, retry)
}
func (s *Session) Page(ctx context.Context, f string, p PageRequest) (FolderPage, error) {
	return s.ListPage(ctx, f, p.Offset, p.Limit)
}

func (c Client) PeekRaw(ctx context.Context, a account.Account, f string, s mail.Summary) ([]byte, error) {
	return c.Backend(a).Raw(ctx, f, s)
}
func (c Client) SetSeen(ctx context.Context, a account.Account, f string, s mail.Summary, v bool) error {
	return c.Backend(a).Seen(ctx, f, s, v)
}
func (c Client) Move(ctx context.Context, a account.Account, f string, s mail.Summary, d string) error {
	return c.Backend(a).Move(ctx, f, s, d)
}
func (c Client) Deliver(ctx context.Context, a account.Account, i account.Identity, d mail.Draft) (Delivery, error) {
	if a.ID == "" || i.AccountID != a.ID {
		return Delivery{}, ErrInvalidTarget
	}
	if i.ID != a.ID {
		return c.smtpDeliver(ctx, a, i, d)
	}
	return c.Backend(a).Submit(ctx, i, d)
}
