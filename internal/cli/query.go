package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
)

type record struct {
	Body       *string         `json:"body,omitempty"`
	Truncated  *bool           `json:"truncated,omitempty"`
	NextOffset *int            `json:"next_offset,omitempty"`
	ID         string          `json:"id"`
	Account    string          `json:"account,omitempty"`
	Email      string          `json:"email,omitempty"`
	Name       string          `json:"name,omitempty"`
	Role       mail.FolderRole `json:"role,omitempty"`
	From       string          `json:"from,omitempty"`
	Subject    string          `json:"subject,omitempty"`
	Date       string          `json:"date,omitempty"`
	Unread     *bool           `json:"unread,omitempty"`
}
type page struct {
	Items []record `json:"items"`
	Next  *string  `json:"next_cursor"`
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}
func (p page) write(out io.Writer, machine bool) error {
	if machine {
		if len(p.Items) == 1 && p.Items[0].Body != nil {
			return json.NewEncoder(out).Encode(p.Items[0])
		}
		return json.NewEncoder(out).Encode(p)
	}
	for _, r := range p.Items {
		fields := []string{r.ID, r.Account, r.Email, r.Name, string(r.Role), r.Date, r.From, r.Subject}
		fields = slices.DeleteFunc(fields, func(s string) bool { return s == "" })
		if _, err := fmt.Fprintln(out, clean(strings.Join(fields, "  "))); err != nil {
			return err
		}
		if r.Body != nil {
			for _, line := range strings.Split(*r.Body, "\n") {
				if _, err := fmt.Fprintln(out, clean(line)); err != nil {
					return err
				}
			}
			if r.NextOffset != nil {
				_, err := fmt.Fprintln(out, "继续阅读 --offset", *r.NextOffset)
				return err
			}
		}
	}
	if p.Next != nil {
		_, err := fmt.Fprintln(out, "下一页 --cursor", *p.Next)
		return err
	}
	return nil
}

func (o options) query(ctx context.Context, p profile.Profile, out io.Writer) error {
	s, err := p.OpenExisting()
	if err != nil {
		return err
	}
	defer s.Close()
	st := s.Store(s.Keys)
	cfg, err := st.Load()
	if err != nil {
		return err
	}
	var accounts []account.Account
	result := page{Items: []record{}}
	for _, a := range cfg.Accounts {
		if cfg.AllowsQuery(a) && (o.account == "" || o.account == a.ID || strings.EqualFold(o.account, a.Email)) {
			accounts = append(accounts, a)
			if o.command == "account list" {
				result.Items = append(result.Items, record{ID: a.ID, Email: a.Email})
			}
		}
	}
	if len(accounts) == 0 || (o.account != "" && len(accounts) != 1) {
		return errDenied
	}
	if o.command != "account list" {
		db, err := storage.OpenExisting(s.Cache, s.Keys, true)
		if err != nil {
			return err
		}
		defer db.Close()
		if err = o.load(ctx, db, accounts, &result); err != nil {
			return err
		}
	}
	// Discard results if the desktop revoked or replaced a mailbox during I/O.
	current, err := st.Load()
	if err != nil {
		return err
	}
	for _, a := range accounts {
		updated, ok := current.AccountByID(a.ID)
		if !ok || !current.AllowsQuery(updated) || mc.GrantFor(updated) != mc.GrantFor(a) {
			return errDenied
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return result.write(out, o.json)
}

func digest(v ...any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

type cursor struct {
	Query    string
	Position storage.Position
}

func (o options) load(ctx context.Context, db *storage.Cache, accounts []account.Account, result *page) error {
	folder := o.folder
	if folder == "" && o.command == "mail list" {
		folder = "inbox"
	}
	var boxes []storage.QueryMailbox
	ids := map[string]string{}
	for _, a := range accounts {
		folders, err := db.Folders(ctx, a)
		if err != nil {
			return err
		}
		b := storage.QueryMailbox{Account: a, ExcludeDrafts: []string{"Drafts", "DRAFT"}}
		for _, f := range folders {
			role := f.DisplayRole()
			if role == mail.RoleDrafts || mail.SystemRole(f.Name) == mail.RoleDrafts {
				b.ExcludeDrafts = append(b.ExcludeDrafts, f.Name)
				continue
			}
			if !f.Selectable {
				continue
			}
			if o.command == "folder list" {
				result.Items = append(result.Items, record{ID: f.Name, Account: a.ID, Name: f.Display, Role: role})
			}
			if folder != "" && (f.Name == folder || string(role) == folder) {
				if b.Folder != "" && b.Folder != f.Name {
					return errFolder
				}
				b.Folder = f.Name
			}
		}
		if folder != "" && b.Folder == "" {
			if folder == "inbox" && a.Protocol() == account.IMAP {
				b.Folder = "INBOX"
			} else {
				continue
			}
		}
		ids[storage.Scope(a)] = a.ID
		boxes = append(boxes, b)
	}
	if o.command == "folder list" {
		return nil
	}
	if len(boxes) == 0 {
		return errFolder
	}
	q := storage.LocalQuery{From: o.from, To: o.to, Subject: o.subject, Text: o.text, Unread: o.unread, HasAttachment: o.attachments, After: o.after, Before: o.before, Limit: o.limit + 1}
	if o.id != "" {
		pos, err := parseID(o.id)
		if err != nil {
			return err
		}
		q.Target = &pos
	}
	binding := digest(ids, folder, q)
	if o.cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(o.cursor)
		var c cursor
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Query != binding {
			return errCursor
		}
		q.Cursor = &c.Position
	}
	hits, err := db.Query(ctx, boxes, q)
	if err != nil {
		return err
	}
	if o.id != "" {
		if len(hits) != 1 || messageID(hits[0]) != o.id {
			return errMissing
		}
	} else if len(hits) > o.limit {
		hits = hits[:o.limit]
		raw, _ := json.Marshal(cursor{binding, hits[o.limit-1].Position})
		next := base64.RawURLEncoding.EncodeToString(raw)
		result.Next = &next
	}
	for _, h := range hits {
		s := h.Summary
		unread := !s.Seen
		r := record{ID: messageID(h), Account: ids[h.Scope], Subject: s.Subject, From: s.From, Date: s.Date.Format(time.RFC3339), Unread: &unread}
		if o.id != "" {
			if err := o.read(ctx, db, h, &r); err != nil {
				return err
			}
		}
		result.Items = append(result.Items, r)
	}
	return nil
}

// IDs are locators, not access tokens. Query always intersects the locator
// with authorized scopes and compares the provider identity again.
type locator struct {
	Scope    string `json:"s"`
	Folder   string `json:"f,omitempty"`
	Validity uint32 `json:"v"`
	UID      uint32 `json:"u"`
	Identity string `json:"i"`
}

func messageID(h storage.Hit) string {
	raw, _ := json.Marshal(locator{h.Scope, h.Folder, h.Validity, h.UID, digest(h.Summary.RemoteID, h.Summary.MessageID)})
	return "m_" + base64.RawURLEncoding.EncodeToString(raw)
}

func parseID(id string) (storage.Position, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "m_"))
	var loc locator
	if err != nil || json.Unmarshal(b, &loc) != nil || loc.Scope == "" || loc.UID == 0 {
		return storage.Position{}, errMissing
	}
	return storage.Position{Scope: loc.Scope, Folder: loc.Folder, Validity: loc.Validity, UID: loc.UID}, nil
}

func (o options) read(ctx context.Context, db *storage.Cache, h storage.Hit, r *record) error {
	raw, err := db.Peek(ctx, h)
	if errors.Is(err, os.ErrNotExist) {
		return errUncached
	}
	if err != nil {
		return err
	}
	msg, err := codec.DecodeMessage(h.Summary, raw)
	if err != nil {
		return err
	}
	body := []rune(msg.Body)
	if o.offset > len(body) {
		return errUsage
	}
	end := min(len(body), o.offset+o.maxChars)
	part := string(body[o.offset:end])
	truncated := end < len(body)
	r.Body = &part
	r.Truncated = &truncated
	if truncated {
		r.NextOffset = &end
	}
	return nil
}
