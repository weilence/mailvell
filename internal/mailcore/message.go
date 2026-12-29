package mailcore

import (
	"context"
	"errors"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

func (c Client) Read(ctx context.Context, a account.Account, folder string, s mail.Summary) (mail.Message, error) {
	raw, err := c.PeekRaw(ctx, a, folder, s)
	if err != nil {
		return mail.Message{Summary: s}, err
	}
	v, err := codec.DecodeMessage(s, raw)
	v.Raw = raw
	return v, err
}

// PeekRaw retrieves the original MIME without decoding or marking it read.
func (c Client) imapRaw(ctx context.Context, a account.Account, folder string, s mail.Summary) ([]byte, error) {
	folder, s = s.Source(folder)
	if s.Size > mail.MaxMessageSize {
		return nil, errors.New("message exceeds the 25 MiB preview limit")
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, err
	}
	if s.UID == 0 || s.Validity == 0 || sel.UIDValidity != s.Validity {
		return nil, errors.New("mailbox changed; refresh the message list")
	}
	return fetchRaw(cl, s, mail.MaxMessageSize)
}

func addresses(list []imap.Address) string {
	var names []string
	for _, a := range list {
		if v := firstAddress([]imap.Address{a}); v != "" {
			names = append(names, v)
		}
	}
	return strings.Join(names, ", ")
}

func fetchRaw(cl *imapclient.Client, s mail.Summary, limit int64) ([]byte, error) {
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Size: limit + 1}}
	ms, err := cl.Fetch(imap.UIDSetNum(imap.UID(s.UID)), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, err
	}
	if len(ms) != 1 || ms[0].UID != imap.UID(s.UID) {
		return nil, errors.New("message no longer exists")
	}
	raw := ms[0].FindBodySection(section)
	if len(raw) == 0 || int64(len(raw)) > limit {
		return nil, errors.New("message exceeds preview limit")
	}

	return raw, nil
}

// ReadMessages reads a batch through one read-only folder selection. Delivery
// is per message so one missing or oversized body cannot hide the others.
func (s *Session) ReadMessages(ctx context.Context, folder string, items []mail.Summary, deliver func(mail.Summary, mail.Message, error)) error {
	return s.run(ctx, func() error {
		if len(items) == 0 {
			return nil
		}
		source, _ := items[0].Source(folder)
		sel, err := s.examineLocked(source)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			name, ref := item.Source(folder)
			if name != source || ref.UID == 0 || ref.Validity == 0 || ref.Validity != sel.UIDValidity {
				return ErrMailboxChanged
			}
			if item.Size > mail.MaxMessageSize {
				deliver(item, mail.Message{}, errors.New("message exceeds the 25 MiB preview limit"))
				continue
			}
			raw, err := fetchRaw(s.client, ref, mail.MaxMessageSize)
			if err != nil {
				deliver(item, mail.Message{}, err)
				continue
			}
			m, err := codec.DecodeMessage(item, raw)
			m.Raw = raw
			deliver(item, m, err)
		}
		return nil
	})
}
