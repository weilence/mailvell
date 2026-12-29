package mailcore

import (
	"context"
	"fmt"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/protocol/gmail"
	"github.com/weilence/mailvell/internal/protocol/graph"
	"github.com/weilence/mailvell/internal/protocol/imap"
	"github.com/weilence/mailvell/internal/protocol/smtp"
)

type Client protocol.Connection

func (c Client) NewSession(ctx context.Context, a account.Account) (*imap.Session, error) {
	return imap.Client(c).NewSession(ctx, a)
}

func (c Client) Backend(a account.Account) protocol.Backend {
	if a.Protocol() == account.Graph {
		return graph.New(protocol.Connection(c), a)
	}
	if a.Protocol() == account.Gmail {
		return gmail.New(protocol.Connection(c), a)
	}
	return imapBackend{c, a}
}

type imapBackend struct {
	c Client
	a account.Account
}

func (b imapBackend) Open(ctx context.Context) (protocol.MailboxSession, error) {
	return b.c.NewSession(ctx, b.a)
}
func (b imapBackend) Raw(ctx context.Context, f string, s mail.Summary) ([]byte, error) {
	return imap.Client(b.c).Raw(ctx, b.a, f, s)
}
func (b imapBackend) Seen(ctx context.Context, f string, s mail.Summary, v bool) error {
	return imap.Client(b.c).SetSeen(ctx, b.a, f, s, v)
}
func (b imapBackend) Move(ctx context.Context, f string, s mail.Summary, d string) error {
	return imap.Client(b.c).Move(ctx, b.a, f, s, d)
}
func (b imapBackend) Submit(ctx context.Context, i account.Identity, d mail.Draft) (protocol.Delivery, error) {
	return smtp.Client(b.c).Deliver(ctx, b.a, i, d)
}
func (b imapBackend) Archive(ctx context.Context, i account.Identity, raw []byte, retry bool) error {
	return imap.Client(b.c).Archive(ctx, b.a, i, raw, retry)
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
func (c Client) Deliver(ctx context.Context, a account.Account, i account.Identity, d mail.Draft) (protocol.Delivery, error) {
	if a.ID == "" || i.AccountID != a.ID {
		return protocol.Delivery{}, protocol.ErrInvalidTarget
	}
	if i.ID != a.ID {
		if a.Protocol() == account.Graph && !i.ServerSaves {
			return protocol.Delivery{}, fmt.Errorf("Graph 无法导入已发送副本，请先在独立发件身份中确认由 SMTP 服务商保存副本")
		}
		return smtp.Client(c).Deliver(ctx, a, i, d)
	}
	return c.Backend(a).Submit(ctx, i, d)
}

func (c Client) Read(ctx context.Context, a account.Account, folder string, s mail.Summary) (mail.Message, error) {
	raw, err := c.PeekRaw(ctx, a, folder, s)
	if err != nil {
		return mail.Message{Summary: s}, err
	}
	v, err := codec.DecodeMessage(s, raw)
	v.Raw = raw
	return v, err
}

// Sync compares the cached UIDs with the mailbox without downloading
// envelopes for messages already cached. It fetches flags for the cached
// UIDs and envelopes only for UIDs newer than the highest cached one.
func (c Client) Sync(ctx context.Context, a account.Account, folder string, state protocol.SyncState, limit uint32) (protocol.SyncChanges, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return protocol.SyncChanges{Validity: state.Validity}, err
	}
	defer session.Close()
	return session.Sync(ctx, folder, state, limit)
}

func (c Client) Folders(ctx context.Context, a account.Account) ([]mail.Folder, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.Folders(ctx)
}

func (c Client) List(ctx context.Context, a account.Account, folder string, offset, limit uint32) ([]mail.Summary, error) {
	page, err := c.ListPage(ctx, a, folder, offset, limit)
	return page.Items, err
}

func (c Client) ListPage(ctx context.Context, a account.Account, folder string, offset, limit uint32) (protocol.FolderPage, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return protocol.FolderPage{}, err
	}
	defer session.Close()
	return session.Page(ctx, folder, protocol.PageRequest{Offset: offset, Limit: limit})
}

func (c Client) Prefetch(ctx context.Context, a account.Account, folder string, items []mail.Summary, save func(mail.Summary, []byte) error) error {
	if len(items) == 0 {
		return nil
	}
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.PrefetchWithYield(ctx, folder, items, save, nil)
}

func (c Client) Send(ctx context.Context, a account.Account, i account.Identity, d mail.Draft) (protocol.Delivery, error) {
	delivery, err := c.Deliver(ctx, a, i, d)
	if err != nil || len(delivery.Raw) == 0 {
		return delivery, err
	}
	return delivery, c.ArchiveSent(ctx, a, i, delivery.Raw)
}

func (c Client) ArchiveSent(ctx context.Context, a account.Account, i account.Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, false)
}

// SaveSent retries only the archive step. A lost APPEND response may
// mean the first copy already exists.
func (c Client) SaveSent(ctx context.Context, a account.Account, i account.Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, true)
}
