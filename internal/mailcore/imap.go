package mailcore

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset"
	messagemail "github.com/emersion/go-message/mail"
	"golang.org/x/net/html"
)

type Folder struct {
	Unseen                       uint32 `json:"-"`
	CountKnown                   bool   `json:"-"`
	Name                         string
	Selectable                   bool
	Sent, Archive, Trash, Drafts bool
}

type Summary struct {
	Cached                                            bool   `json:"-"`
	Preview                                           string `json:"-"`
	HasAttachments                                    bool   `json:"-"`
	UID                                               imap.UID
	Validity                                          uint32
	Parent, To, Cc, Subject, From, ReplyTo, MessageID string
	Date                                              time.Time
	Seen                                              bool
	Size                                              int64
}

type Message struct {
	Raw         []byte
	Summary     Summary
	Body        string
	Attachments []Attachment
}

type Client struct {
	Secrets SecretStore
	Roots   *x509.CertPool
}

var (
	ErrMailboxChanged      = errors.New("mailbox UIDVALIDITY changed")
	ErrUnsupportedMove     = errors.New("server lacks safe MOVE or UIDPLUS")
	ErrFolderMissing       = errors.New("target folder does not exist")
	ErrSourceFolderMissing = errors.New("source folder does not exist")
	ErrInvalidTarget       = errors.New("invalid message target")
	ErrAuthFailed          = errors.New("authentication failed")
)

// PermanentError marks an operation that retrying the same target cannot fix.
// Other errors are treated as transient by the offline operation queue.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}
func permanent(err error) error { return &PermanentError{Err: err} }

// commandError classifies definite IMAP refusals; a generic NO, a transport
// error or a timeout stays transient so the queued intent can be retried.
func commandError(err error) error {
	if err == nil || IsPermanent(err) {
		return err
	}
	var e *imap.Error
	if errors.As(err, &e) {
		if e.Type == imap.StatusResponseTypeBad {
			return permanent(err)
		}
		switch e.Code {
		case imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed,
			imap.ResponseCodeNoPerm, imap.ResponseCodeNonExistent, imap.ResponseCodeTryCreate,
			imap.ResponseCodeAlreadyExists:
			return permanent(err)
		}
	}
	return err
}

func missingFolder(err error) bool {
	var e *imap.Error
	return errors.As(err, &e) && (e.Code == imap.ResponseCodeNonExistent || e.Code == imap.ResponseCodeTryCreate)
}

func (c Client) connect(ctx context.Context, a Account) (*imapclient.Client, error) {
	if err := a.Incoming.Validate(); err != nil {
		return nil, err
	}
	secret, err := c.Secrets.Get(a.secretKey())
	if err != nil {
		return nil, err
	}
	return c.loginIMAP(ctx, a.Incoming, secret)
}

func (c Client) loginIMAP(ctx context.Context, ep Endpoint, secret string) (*imapclient.Client, error) {
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", ep.Address())
	if err != nil {
		return nil, err
	}
	conn = guard(ctx, conn)
	opts := &imapclient.Options{TLSConfig: &tls.Config{RootCAs: c.Roots, ServerName: ep.Host, MinVersion: tls.VersionTLS12}}
	var cl *imapclient.Client
	if ep.Security == "TLS" {
		tc := tls.Client(conn, opts.TLSConfig)
		if err = tc.HandshakeContext(ctx); err == nil {
			var stream net.Conn = tc
			if needsIMAPID(ep.Host) {
				stream, err = identifyNetEase(tc)
				if err != nil {
					conn.Close()
					return nil, err
				}
			}
			cl = imapclient.New(stream, opts)
		}
	} else {
		cl, err = imapclient.NewStartTLS(conn, opts)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err = cl.Login(ep.Username, secret).Wait(); err != nil {
		cl.Close()
		var e *imap.Error
		if errors.As(err, &e) && (e.Code == imap.ResponseCodeAuthenticationFailed || e.Code == imap.ResponseCodeAuthorizationFailed) {
			return nil, permanent(fmt.Errorf("%w: %v", ErrAuthFailed, err))
		}
		return nil, err
	}
	return cl, nil
}

func (c Client) Folders(ctx context.Context, a Account) ([]Folder, error) {
	cl, err := c.connect(ctx, a)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	var opts imap.ListOptions
	if cl.Caps().Has(imap.CapListStatus) {
		opts.ReturnStatus = &imap.StatusOptions{NumUnseen: true}
	}
	data, err := cl.List("", "*", &opts).Collect()
	if err != nil && opts.ReturnStatus != nil && ctx.Err() == nil {
		data, err = cl.List("", "*", nil).Collect()
	}
	if err != nil {
		return nil, err
	}
	out := make([]Folder, 0, len(data))
	for _, f := range data {
		v := Folder{Name: f.Mailbox, Selectable: true}
		if f.Status != nil && f.Status.NumUnseen != nil {
			v.CountKnown = true
			v.Unseen = *f.Status.NumUnseen
		}
		for _, attr := range f.Attrs {
			switch strings.ToLower(string(attr)) {
			case "\\noselect":
				v.Selectable = false
			case "\\sent":
				v.Sent = true
			case "\\drafts":
				v.Drafts = true
			case "\\archive":
				v.Archive = true
			case "\\trash":
				v.Trash = true
			}
		}
		if v.Selectable {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if strings.EqualFold(out[i].Name, "INBOX") {
			return !strings.EqualFold(out[j].Name, "INBOX")
		}
		if strings.EqualFold(out[j].Name, "INBOX") {
			return false
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func firstAddress(as []imap.Address) string {
	if len(as) == 0 {
		return ""
	}
	a := as[0]
	if a.Host == "" {
		return ""
	}
	return (&mail.Address{Name: a.Name, Address: a.Mailbox + "@" + a.Host}).String()
}

func (c Client) List(ctx context.Context, a Account, folder string, offset, limit uint32) ([]Summary, error) {
	if limit == 0 || limit > 200 {
		limit = 100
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
	if offset >= sel.NumMessages {
		return nil, nil
	}
	end := sel.NumMessages - offset
	start := uint32(1)
	if end > limit {
		start = end - limit + 1
	}
	var set imap.SeqSet
	set.AddRange(start, end)
	data, err := cl.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true}).Collect()
	if err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(data))
	for _, m := range data {
		out = append(out, summaryFromFetch(m, sel.UIDValidity))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UID > out[j].UID })
	return out, nil
}

func summaryFromFetch(m *imapclient.FetchMessageBuffer, validity uint32) Summary {
	v := Summary{UID: m.UID, Validity: validity, Date: m.InternalDate, Size: m.RFC822Size}
	if m.Envelope != nil {
		v.To = addresses(m.Envelope.To)
		v.Cc = addresses(m.Envelope.Cc)
		if ids := m.Envelope.InReplyTo; len(ids) > 0 {
			v.Parent = ids[len(ids)-1]
		}
		v.Subject = m.Envelope.Subject
		v.From = firstAddress(m.Envelope.From)
		v.ReplyTo = firstAddress(m.Envelope.ReplyTo)
		if v.ReplyTo == "" {
			v.ReplyTo = v.From
		}
		v.MessageID = m.Envelope.MessageID
		if !m.Envelope.Date.IsZero() {
			v.Date = m.Envelope.Date
		}
	}
	for _, f := range m.Flags {
		if f == imap.FlagSeen {
			v.Seen = true
			break
		}
	}
	return v
}

// SyncState identifies the cached messages of one folder at a UIDVALIDITY.
type SyncState struct {
	Validity uint32
	UIDs     []imap.UID
}

// SyncChanges describes what an incremental refresh found. Full asks the
// caller to reload the newest page instead: the folder's UIDVALIDITY changed
// or more than limit messages are new. Existing holds the seen flag for every
// cached UID still present; Removed lists cached UIDs that vanished.
type SyncChanges struct {
	Validity uint32
	Full     bool
	More     bool
	Added    []Summary
	Existing map[imap.UID]bool
	Removed  []imap.UID
}

// Sync compares the cached UIDs with the mailbox without downloading
// envelopes for messages already cached. It fetches flags for the cached
// UIDs and envelopes only for UIDs newer than the highest cached one.
func (c Client) Sync(ctx context.Context, a Account, folder string, state SyncState, limit uint32) (SyncChanges, error) {
	changes := SyncChanges{Validity: state.Validity}
	if limit == 0 || limit > 200 {
		limit = 100
	}
	if state.Validity == 0 || len(state.UIDs) == 0 {
		changes.Full = true
		return changes, nil
	}
	var known imap.UIDSet
	for _, uid := range state.UIDs {
		if uid == 0 {
			changes.Full = true
			return changes, nil
		}
		known.AddNum(uid)
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return changes, err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return changes, err
	}
	if sel.UIDValidity != state.Validity {
		changes.Full = true
		return changes, nil
	}
	fetched, err := cl.Fetch(known, &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil {
		return changes, err
	}
	present := make(map[imap.UID]bool, len(fetched))
	changes.Existing = make(map[imap.UID]bool, len(fetched))
	for _, m := range fetched {
		present[m.UID] = true
		seen := false
		for _, f := range m.Flags {
			if f == imap.FlagSeen {
				seen = true
				break
			}
		}
		changes.Existing[m.UID] = seen
	}
	highest := imap.UID(0)
	for _, uid := range state.UIDs {
		if uid > highest {
			highest = uid
		}
		if !present[uid] {
			changes.Removed = append(changes.Removed, uid)
		}
	}
	if highest < ^imap.UID(0) {
		var newer imap.UIDSet
		newer.AddRange(highest+1, 0)
		found, err := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{newer}}, &imap.SearchOptions{}).Wait()
		if err != nil {
			return changes, err
		}
		var uids []imap.UID
		for _, uid := range found.AllUIDs() {
			// Some servers return the last message even when the range
			// starts above it; it is already part of the cached state.
			if uid > highest {
				uids = append(uids, uid)
			}
		}
		if len(uids) > int(limit) {
			changes.Full = true
			changes.Added = nil
			changes.Existing = nil
			changes.Removed = nil
			return changes, nil
		}
		if len(uids) > 0 {
			var set imap.UIDSet
			set.AddNum(uids...)
			data, err := cl.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true}).Collect()
			if err != nil {
				return changes, err
			}
			for _, m := range data {
				if m.UID > highest {
					changes.Added = append(changes.Added, summaryFromFetch(m, state.Validity))
				}
			}
			sort.SliceStable(changes.Added, func(i, j int) bool { return changes.Added[i].UID > changes.Added[j].UID })
		}
	}
	changes.More = len(present)+len(changes.Added) < int(sel.NumMessages)
	return changes, nil
}

const MaxMessageSize = 25 << 20

func DecodeMessage(s Summary, raw []byte) (Message, error) {
	m := Message{Summary: s}
	if len(raw) == 0 || len(raw) > MaxMessageSize {
		return m, errors.New("invalid message size")
	}
	var err error
	m.Body, m.Attachments, err = parseBody(raw)
	return m, err
}

func (c Client) Read(ctx context.Context, a Account, folder string, s Summary) (Message, error) {
	v := Message{Summary: s}
	if s.Size > MaxMessageSize {
		return v, errors.New("message exceeds the 25 MiB preview limit")
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return v, err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return v, err
	}
	if s.UID == 0 || s.Validity == 0 || sel.UIDValidity != s.Validity {
		return v, errors.New("mailbox changed; refresh the message list")
	}
	raw, err := fetchRaw(cl, s, MaxMessageSize)
	if err != nil {
		return v, err
	}
	v, err = DecodeMessage(s, raw)
	v.Raw = raw
	if err != nil {
		return v, err
	}
	return v, nil
}

func parseBody(raw []byte) (string, []Attachment, error) {
	r, err := messagemail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return "", nil, err
	}
	defer r.Close()
	var plain, rich []string
	var attachments []Attachment
	for {
		part, e := r.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return "", nil, e
		}
		switch h := part.Header.(type) {
		case *messagemail.InlineHeader:
			typ, _, _ := h.ContentType()
			if typ != "text/plain" && typ != "text/html" {
				continue
			}
			b, e := io.ReadAll(io.LimitReader(part.Body, MaxMessageSize))
			if e != nil {
				return "", nil, e
			}
			if typ == "text/plain" {
				plain = append(plain, string(b))
			} else {
				rich = append(rich, HTMLText(string(b)))
			}
		case *messagemail.AttachmentHeader:
			n, _ := h.Filename()
			if n == "" {
				n = "attachment.bin"
			}
			data, e := io.ReadAll(io.LimitReader(part.Body, MaxMessageSize))
			if e != nil {
				return "", nil, e
			}
			attachments = append(attachments, Attachment{n, data})
		}
	}
	if len(plain) > 0 {
		return strings.Join(plain, "\n\n"), attachments, nil
	}
	return strings.Join(rich, "\n\n"), attachments, nil
}

// HTMLText extracts a safe plain-text preview. It never executes or loads anything.
func HTMLText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var out strings.Builder
	skip := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(out.String())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			t := z.Token()
			tag := strings.ToLower(t.Data)
			if tag == "script" || tag == "style" || tag == "head" {
				if t.Type == html.StartTagToken {
					skip++
				} else if t.Type == html.EndTagToken && skip > 0 {
					skip--
				}
			}
			if skip == 0 && (tag == "p" || tag == "br" || tag == "div" || tag == "li" || tag == "tr") {
				out.WriteString("\n")
			}
		case html.TextToken:
			if skip == 0 {
				out.WriteString(z.Token().Data)
			}
		}
	}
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

// The IMAP library manages its own deadlines. Closing the transport also
// interrupts greeting, STARTTLS and commands blocked waiting for a reply.
type guarded struct {
	net.Conn
	cancel context.CancelFunc
	stop   func() bool
}

func (g *guarded) Close() error { g.stop(); g.cancel(); return g.Conn.Close() }
func guard(ctx context.Context, c net.Conn) net.Conn {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	return &guarded{c, cancel, context.AfterFunc(ctx, func() { c.Close() })}
}

// SetSeen sets the target flag explicitly. Messages already gone from the
// source folder are treated as complete so a replay after a timeout or a
// concurrent move has no second side effect.
func (c Client) SetSeen(ctx context.Context, a Account, folder string, s Summary, seen bool) error {
	if folder == "" || s.Validity == 0 || s.UID == 0 {
		return permanent(fmt.Errorf("%w: folder, UIDVALIDITY and UID are required", ErrInvalidTarget))
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, nil).Wait()
	if err != nil {
		if missingFolder(err) {
			return permanent(fmt.Errorf("%w: %s", ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return permanent(fmt.Errorf("%w: expected %d, server has %d", ErrMailboxChanged, s.Validity, sel.UIDValidity))
	}
	data, err := cl.Fetch(imap.UIDSetNum(s.UID), &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil {
		return commandError(err)
	}
	found, current := false, false
	for _, m := range data {
		if m.UID != s.UID {
			continue
		}
		found = true
		for _, f := range m.Flags {
			if f == imap.FlagSeen {
				current = true
			}
		}
	}
	if !found || current == seen {
		return nil
	}
	op := imap.StoreFlagsAdd
	if !seen {
		op = imap.StoreFlagsDel
	}
	return commandError(cl.Store(imap.UIDSetNum(s.UID), &imap.StoreFlags{Op: op, Flags: []imap.Flag{imap.FlagSeen}, Silent: true}, nil).Close())
}

// Move checks the source folder UIDVALIDITY, the target folder and the source
// UID before moving. A missing source UID is complete: a replay after a
// timeout finds nothing left to move and never repeats a side effect.
func (c Client) Move(ctx context.Context, a Account, folder string, s Summary, dest string) error {
	if folder == "" || dest == "" || s.Validity == 0 || s.UID == 0 {
		return permanent(fmt.Errorf("%w: source, destination and message identity are required", ErrInvalidTarget))
	}
	if dest == folder {
		return permanent(fmt.Errorf("%w: source and destination are the same", ErrInvalidTarget))
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, nil).Wait()
	if err != nil {
		if missingFolder(err) {
			return permanent(fmt.Errorf("%w: %s", ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return permanent(fmt.Errorf("%w: expected %d, server has %d", ErrMailboxChanged, s.Validity, sel.UIDValidity))
	}
	if !cl.Caps().Has(imap.CapMove) && !cl.Caps().Has(imap.CapUIDPlus) {
		return permanent(ErrUnsupportedMove)
	}
	folders, err := cl.List("", "*", nil).Collect()
	if err != nil {
		return commandError(err)
	}
	exists := false
	for _, f := range folders {
		if f.Mailbox == dest || (strings.EqualFold(dest, "INBOX") && strings.EqualFold(f.Mailbox, "INBOX")) {
			exists = true
			break
		}
	}
	if !exists {
		return permanent(fmt.Errorf("%w: %s", ErrFolderMissing, dest))
	}
	data, err := cl.Fetch(imap.UIDSetNum(s.UID), &imap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return commandError(err)
	}
	found := false
	for _, m := range data {
		if m.UID == s.UID {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	_, err = cl.Move(imap.UIDSetNum(s.UID), dest).Wait()
	return commandError(err)
}

func Special(fs []Folder, role string) string {
	for _, f := range fs {
		if role == "sent" && f.Sent || role == "archive" && f.Archive || role == "trash" && f.Trash {
			return f.Name
		}
	}
	for _, f := range fs {
		for _, n := range map[string][]string{"sent": {"sent", "sent items", "sent messages", "已发送", "已发送邮件"}, "archive": {"archive", "archives", "归档"}, "trash": {"trash", "deleted items", "已删除", "废纸篓"}}[role] {
			if strings.EqualFold(f.Name, n) {
				return f.Name
			}
		}
	}
	return ""
}
func fetchRaw(cl *imapclient.Client, s Summary, limit int64) ([]byte, error) {
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Size: limit + 1}}
	ms, err := cl.Fetch(imap.UIDSetNum(s.UID), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, err
	}
	if len(ms) != 1 || ms[0].UID != s.UID {
		return nil, errors.New("message no longer exists")
	}
	raw := ms[0].FindBodySection(section)
	if len(raw) == 0 || int64(len(raw)) > limit {
		return nil, errors.New("message exceeds preview limit")
	}

	return raw, nil
}

// Prefetch uses EXAMINE + BODY.PEEK and one connection for the batch.
// An unseen message must stay unseen until the user actually opens it.
func (c Client) Prefetch(ctx context.Context, a Account, folder string, items []Summary, save func(Summary, []byte) error) error {
	if len(items) == 0 {
		return nil
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return err
	}
	for _, s := range items {
		if err = ctx.Err(); err != nil {
			return err
		}
		if s.UID == 0 || s.Validity == 0 || s.Validity != sel.UIDValidity {
			return errors.New("mailbox changed during prefetch")
		}
		raw, err := fetchRaw(cl, s, 5<<20)
		if err != nil {
			return err
		}
		if err = save(s, raw); err != nil {
			return err
		}
	}
	return nil
}
