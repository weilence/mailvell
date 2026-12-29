package mailcore

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	wire "github.com/emersion/go-imap"
	legacy "github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/responses"
	"github.com/emersion/go-imap/utf7"
	"github.com/emersion/go-imap/v2"
)

const gmailExt = "X-GM-EXT-1"

// IMAPLocation is the real, read-only source of a projected message.
// Local keys must never be sent as IMAP UIDs.
type IMAPLocation struct {
	Folder   string
	Validity uint32
	UID      LocalID
	Views    []string
}

func (s Summary) source(folder string) (string, Summary) {
	if p := s.IMAP; p != nil {
		folder, s.Validity, s.UID = p.Folder, p.Validity, p.UID
	}
	return folder, s
}

// go-imap/v2 does not expose arbitrary FETCH items. Only the extension
// reader uses v1, on a separate authenticated connection. The existing
// v2 session owns IDLE, header/body fetching and all standard commands.
type gmailReader struct {
	client  Client
	account Account
	conn    *legacy.Client
	folders []Folder
	listed  bool
}

func (g *gmailReader) close() {
	if g.conn != nil {
		g.conn.Terminate()
		g.conn = nil
	}
}

func (g *gmailReader) open(ctx context.Context, lifetime context.Context) error {
	if g.conn != nil {
		return nil
	}
	ep := g.account.Incoming
	if err := ep.Validate(); err != nil {
		return err
	}
	auth, err := g.client.credentials(ctx, g.account.Grant, ep, true, g.account.secretKey())
	if err != nil {
		return err
	}
	raw, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", ep.Address())
	if err != nil {
		return err
	}
	conn := guardLifetime(lifetime, raw)
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	defer func() {
		if g.conn == nil {
			conn.Close()
		}
	}()
	cfg := &tls.Config{RootCAs: g.client.Roots, ServerName: ep.Host, MinVersion: tls.VersionTLS12}
	if ep.Security == "TLS" {
		tc := tls.Client(conn, cfg)
		if err = tc.HandshakeContext(ctx); err != nil {
			return err
		}
		conn = tc
	}
	cl, err := legacy.New(conn)
	if err != nil {
		return err
	}
	cl.ErrorLog = log.New(io.Discard, "", 0)
	// The account worker cancels blocked commands through the job context.
	// A per-command deadline would also close this connection while IDLE
	// is running on the primary session.
	if ep.Security != "TLS" {
		if err = cl.StartTLS(cfg); err != nil {
			return err
		}
	}
	if auth.oauth {
		err = cl.Authenticate(xoauth2{ep.Username, auth.secret})
	} else {
		err = cl.Login(ep.Username, auth.secret)
	}
	if err != nil {
		return ErrAuthFailed
	}
	ok, err := cl.Support(gmailExt)
	if err != nil {
		return err
	}
	if !ok {
		return ErrMailboxChanged
	}
	g.conn = cl
	return nil
}

func (g *gmailReader) search(key string, value any) ([]uint32, error) {
	result := new(responses.Search)
	status, err := g.conn.Execute(&wire.Command{Name: "UID SEARCH", Arguments: []any{wire.RawString(key), value}}, result)
	if err != nil {
		return nil, err
	}
	if err = status.Err(); err != nil {
		return nil, err
	}
	slices.Sort(result.Ids)
	return result.Ids, nil
}

// Resolve mutations in the requested IMAP mailbox, not the All Mail
// mailbox. A removed label must never cause a MOVE on a different message.
func (c Client) gmailTarget(ctx context.Context, a Account, folder string, s Summary) (Summary, error) {
	id, err := strconv.ParseUint(s.RemoteID, 10, 64)
	if err != nil || id == 0 {
		return Summary{}, permanent(ErrInvalidTarget)
	}
	g := gmailReader{client: c, account: a}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err = g.open(ctx, ctx); err != nil {
		return Summary{}, err
	}
	defer g.close()
	box, err := g.conn.Select(folder, true)
	if err != nil {
		return Summary{}, err
	}
	ids, err := g.search("X-GM-MSGID", wire.RawString(strconv.FormatUint(id, 10)))
	if err != nil {
		return Summary{}, err
	}
	if len(ids) == 0 {
		return Summary{}, nil
	}
	if len(ids) != 1 || ids[0] == 0 || box.UidValidity == 0 {
		return Summary{}, permanent(ErrInvalidTarget)
	}
	return Summary{UID: LocalID(ids[0]), Validity: box.UidValidity}, nil
}

var systemLabels = map[FolderRole]string{
	RoleInbox: "\\Inbox", RoleSent: "\\Sent", RoleDrafts: "\\Draft", RoleStarred: "\\Starred", RoleImportant: "\\Important",
}

func (g *gmailReader) role(name string) FolderRole {
	for _, f := range g.folders {
		if f.Selectable && f.Name == name {
			return f.Role
		}
	}
	return ""
}

func (g *gmailReader) source(folder string) string {
	switch g.role(folder) {
	case RoleJunk, RoleTrash:
		return folder
	}
	for _, f := range g.folders {
		if f.Selectable && f.Role == RoleAll {
			return f.Name
		}
	}
	return ""
}

// Both the capability and a selectable SPECIAL-USE All mailbox must
// be present. A translated folder name alone never selects this mode.
func (s *Session) listedFolders(data []*imap.ListData) []Folder {
	fs := IMAPFolders(s.host, data)
	if s.gm == nil {
		return fs
	}
	s.gm.listed = true
	s.gm.folders = nil
	for _, row := range data {
		if imapRole(row.Mailbox, row.Attrs) != RoleAll {
			continue
		}
		for _, f := range fs {
			if f.Selectable && f.Name == row.Mailbox {
				for i := range fs {
					fs[i].AccountView = true
				}
				s.gm.folders = fs
				return fs
			}
		}
	}
	return fs
}

func SharedViews(fs []Folder) bool { return len(fs) > 0 && fs[0].AccountView }

func (s *Session) GmailListReady() bool { return s.gm != nil && s.gm.listed }

func (s *Session) HasGmailExtension() bool { return s.gm != nil }

func (s *Session) GmailSource(folder string) string {
	if s.gm == nil || len(s.gm.folders) == 0 {
		return ""
	}
	return s.gm.source(folder)
}

func (g *gmailReader) views(source string, m *wire.Message) ([]string, error) {
	if g.role(source) != RoleAll {
		return []string{source}, nil
	}
	labels, ok := m.Items["X-GM-LABELS"].([]any)
	if !ok {
		return nil, errGmailResponse
	}
	names := map[string]bool{}
	for _, v := range labels {
		label, err := wire.ParseString(v)
		if err != nil {
			return nil, err
		}
		label, err = utf7.Encoding.NewDecoder().String(label)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(label, "\\") {
			label = strings.ToLower(label)
		}
		names[label] = true
	}
	if slices.Contains(m.Flags, wire.FlaggedFlag) {
		names["\\starred"] = true
	}
	if slices.Contains(m.Flags, wire.DraftFlag) {
		names["\\draft"] = true
	}
	views := []string{source}
	for _, f := range g.folders {
		if !f.Selectable || f.Name == source || f.Role == RoleTrash || f.Role == RoleJunk {
			continue
		}
		name := strings.ToLower(systemLabels[f.Role])
		if name == "" {
			name = f.Name
		}
		if names[name] || f.Role == RoleDrafts && names["\\drafts"] {
			views = append(views, f.Name)
		}
	}
	return views, nil
}

type GmailIMAPPage struct {
	Validity uint32
	Source   string
	Items    []Summary
	More     bool
	Depth    int
}

func (g *gmailReader) fetch(set *wire.SeqSet, byUID bool, out map[uint32]*wire.Message) error {
	if set.Empty() {
		return nil
	}
	fields := []wire.FetchItem{wire.FetchUid, wire.FetchFlags, "X-GM-MSGID", "X-GM-THRID", "X-GM-LABELS"}
	ch := make(chan *wire.Message, 32)
	done := make(chan error, 1)
	fn := g.conn.Fetch
	if byUID {
		fn = g.conn.UidFetch
	}
	go func() { done <- fn(set, fields, ch) }()
	for m := range ch {
		if m.Uid != 0 && m.Items["X-GM-MSGID"] != nil {
			out[m.Uid] = m
		}
	}
	return <-done
}

// Refresh the recent source window and all previously indexed UIDs.
// Sparse labels can reach further back than All Mail's first page.
func (s *Session) GmailPage(ctx context.Context, folder string, depth int, known []Summary) (GmailIMAPPage, error) {
	g := s.gm
	source := s.GmailSource(folder)
	page := GmailIMAPPage{Source: source, Depth: depth}
	if source == "" || depth < 1 {
		return page, ErrInvalidTarget
	}
	if err := g.open(ctx, s.lifetime); err != nil {
		return page, err
	}
	cl := g.conn
	stop := context.AfterFunc(ctx, func() { cl.Terminate() })
	defer stop()
	box, err := cl.Select(source, true)
	if err != nil {
		return page, err
	}
	validity, total := box.UidValidity, box.Messages
	page.Validity = validity
	if validity == 0 {
		return page, ErrMailboxChanged
	}
	byUID := map[uint32]*wire.Message{}
	if total > 0 {
		set := new(wire.SeqSet)
		start := max(1, int(total)-depth+1)
		set.AddRange(uint32(start), total)
		if err = g.fetch(set, false, byUID); err != nil {
			return page, err
		}
	}
	if len(byUID) != min(int(total), depth) {
		return page, errGmailResponse
	}
	extraSet := map[uint32]bool{}
	for _, item := range known {
		if loc := item.IMAP; loc != nil && loc.Validity == validity && byUID[uint32(loc.UID)] == nil {
			extraSet[uint32(loc.UID)] = true
		}
	}
	page.More = int(total) > depth
	if folder != source && page.More {
		label := systemLabels[g.role(folder)]
		if label == "" {
			label, err = utf7.Encoding.NewEncoder().String(folder)
			if err != nil {
				return page, err
			}
		}
		ids, e := g.search("X-GM-LABELS", label)
		if e != nil {
			return page, e
		}
		page.More = len(ids) > depth
		for _, id := range ids[max(0, len(ids)-depth):] {
			if byUID[id] == nil {
				extraSet[id] = true
			}
		}
	}
	extra := slices.Sorted(maps.Keys(extraSet))
	for chunk := range slices.Chunk(extra, 200) {
		set := new(wire.SeqSet)
		set.AddNum(chunk...)
		if err = g.fetch(set, true, byUID); err != nil {
			return page, err
		}
	}
	cached := map[string]Summary{}
	for _, item := range known {
		if item.IMAP != nil && item.IMAP.Validity == validity {
			cached[item.RemoteID] = item
		}
	}
	seen := map[string]bool{}
	var missing []imap.UID
	for uid, m := range byUID {
		id, _ := wire.ParseString(m.Items["X-GM-MSGID"])
		if n, e := strconv.ParseUint(id, 10, 64); e != nil || n == 0 || seen[id] {
			return page, errGmailResponse
		}
		seen[id] = true
		if _, ok := cached[id]; !ok {
			missing = append(missing, imap.UID(uid))
		}
	}
	// Fetch headers once, through the same parser used for ordinary IMAP.
	headers := map[imap.UID]Summary{}
	if len(missing) > 0 {
		err = s.run(ctx, func() error {
			sel, e := s.examineLocked(source)
			if e != nil {
				return e
			}
			if sel.UIDValidity != validity {
				return ErrMailboxChanged
			}
			for chunk := range slices.Chunk(missing, 100) {
				data, e := s.client.Fetch(imap.UIDSetNum(chunk...), summaryFetchOptions()).Collect()
				if e != nil {
					return e
				}
				for _, m := range data {
					item := summaryFromFetch(m, validity)
					item.ReceivedAt = m.InternalDate.UnixMilli()
					headers[m.UID] = item
				}
			}
			return nil
		})
		if err != nil {
			return page, err
		}
	}
	for uid, m := range byUID {
		id, _ := wire.ParseString(m.Items["X-GM-MSGID"])
		item, ok := cached[id]
		if !ok {
			item, ok = headers[imap.UID(uid)]
			if !ok {
				return page, errors.New("Gmail 邮件已变化，请重试同步")
			}
		} else if uint32(item.IMAP.UID) != uid {
			return page, ErrMailboxChanged
		}
		views, e := g.views(source, m)
		if e != nil {
			return page, e
		}
		item.IMAP = &IMAPLocation{Folder: source, Validity: validity, UID: imap.UID(uid), Views: views}
		item.RemoteID = id
		item.RemoteThread, _ = wire.ParseString(m.Items["X-GM-THRID"])
		item.Seen = slices.Contains(m.Flags, wire.SeenFlag)
		page.Items = append(page.Items, item)
	}
	return page, nil
}

// ApplyIMAPMove projects a pending MOVE without changing the physical UID
// used to read the cached message before the next reconciliation.
func (s *Summary) ApplyIMAPMove(folders []Folder, from, to string) bool {
	loc := *s.IMAP
	loc.Views = slices.Clone(loc.Views)
	g := gmailReader{folders: folders}
	if g.role(to) == RoleJunk || g.role(to) == RoleTrash {
		loc.Views = []string{to}
	} else {
		remove := from
		if g.role(to) == RoleAll {
			remove = "INBOX"
		}
		loc.Views = slices.DeleteFunc(loc.Views, func(v string) bool { return v == remove || g.role(v) == RoleJunk || g.role(v) == RoleTrash })
		for _, name := range []string{to, g.source(to)} {
			if name != "" && !slices.Contains(loc.Views, name) {
				loc.Views = append(loc.Views, name)
			}
		}
	}
	s.IMAP = &loc
	return slices.Contains(loc.Views, from)
}
