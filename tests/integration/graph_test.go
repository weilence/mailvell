package integration_test

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/protocol/graph"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"golang.org/x/oauth2"
)

type graphTransport func(*http.Request) (*http.Response, error)

func (f graphTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGraphMailbox(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	a := account.Account{ID: "one", Email: "reader@example.org", Grant: oauth.Grant{ID: "new", Provider: oauth.Outlook, Protocol: account.Graph}}
	auth := oauth.New(nil)
	if err = auth.Install(ctx, oauth.Grant{}, a.Grant, &oauth2.Token{AccessToken: "synthetic", Expiry: time.Now().Add(time.Hour)}, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	c := mailcore.Client{OAuth: auth, IDs: db}
	transport := http.DefaultTransport
	defer func() { http.DefaultTransport = transport }()
	const first = `{"value":[{"id":"opaque-A=","receivedDateTime":"2026-01-02T00:00:00Z","subject":"new","hasAttachments":true,"internetMessageHeaders":[{"name":"From","value":"alice@example.org"}]}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/mailFolders/INBOX/messages?$skip=9"}`
	var changed, moved, sent, invalid bool
	http.DefaultTransport = graphTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "graph.microsoft.com" || r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Prefer") != `IdType="ImmutableId"` {
			t.Fatal("unexpected destination or token")
		}
		w := httptest.NewRecorder()
		body, _ := io.ReadAll(r.Body)
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/v1.0/") {
		case "GET me":
			w.WriteString(`{"mail":"reader@example.org"}`)
		case "GET me/mailFolders/inbox":
			w.WriteString(`{"id":"folder"}`)
		case "POST $batch":
			w.WriteString(`{"responses":[{"id":"inbox","status":200,"body":{"id":"folder"}},{"id":"archive","status":200,"body":{"id":"archiveId"}}]}`)
		case "GET me/mailFolders":
			w.WriteString(`{"value":[{"id":"folder","displayName":"收件箱","unreadItemCount":3,"childFolderCount":1},{"id":"archiveId","displayName":"归档"}]}`)
		case "GET me/mailFolders/folder/childFolders":
			w.WriteString(`{"value":[{"id":"nested","displayName":"team"}]}`)
		case "GET me/mailFolders/INBOX/messages/delta":
			const delta = "https://graph.microsoft.com/v1.0/me/mailFolders/INBOX/messages/delta?"
			switch r.URL.RawQuery {
			case "$skiptoken=2":
				w.WriteString(`{"value":[],"@odata.deltaLink":"` + delta + `$deltatoken=3"}`)
			case "$deltatoken=3", "$deltatoken=4":
				w.WriteString(`{"value":[{"id":"opaque-A=","@removed":{"reason":"deleted"}}],"@odata.deltaLink":"` + delta + `$deltatoken=4"}`)
			case "$deltatoken=expired":
				w.WriteHeader(410)
			default:
				if r.URL.Query().Get("$select") == "" {
					t.Fatal("unexpected delta query")
				}
				w.WriteString(strings.Replace(first, "messages?$skip=9", "messages/delta?$skiptoken=2", 1))
			}
		case "GET me/messages/opaque-A=":
			w.WriteString(`{"id":"opaque-A=","parentFolderId":"archiveId"}`)
		case "GET me/mailFolders/INBOX/messages":
			if invalid {
				w.WriteString(strings.Replace(first, "graph.microsoft.com", "example.org", 1))
			} else if r.URL.Query().Get("$skip") == "9" {
				w.WriteString(`{"value":[{"id":"opaque-B=","receivedDateTime":"2026-01-01T00:00:00Z","subject":"old"}]}`)
			} else {
				w.WriteString(first)
			}
		case "GET me/messages/opaque-A=/$value":
			w.WriteString("Subject: new\r\n\r\nhello")
		case "PATCH me/messages/opaque-A=":
			changed = string(body) == `{"isRead":true}`
		case "POST me/messages/opaque-A=/move":
			moved = string(body) == `{"destinationId":"archiveId"}`
		case "POST me/sendMail":
			raw, e := base64.StdEncoding.DecodeString(string(body))
			sent = e == nil && r.Header.Get("Content-Type") == "text/plain" && strings.Contains(string(raw), "Bcc: hidden@example.org")
			w.WriteHeader(202)
		default:
			t.Fatal("unexpected Graph request", r.Method, r.URL.Path)
		}
		return w.Result(), nil
	})
	if graph.Verify(ctx, "wrong@example.org", "synthetic") == nil {
		t.Fatal("wrong primary address accepted")
	}
	if err = graph.Verify(ctx, a.Email, "synthetic"); err != nil {
		t.Fatal(err)
	}
	folders, err := c.Folders(ctx, a)
	if err != nil || len(folders) != 3 || folders[0].Name != "INBOX" || folders[0].Unseen != 3 || folders[1].Role != mail.RoleArchive || folders[2].ParentID != "INBOX" {
		t.Fatal(folders, err)
	}
	for offset := range 2 {
		page, e := c.ListPage(ctx, a, "INBOX", uint32(offset), 1)
		if e != nil || len(page.Items) != 1 || page.More != (offset == 0) {
			t.Fatal(page, e)
		}
		if e = db.StorePage(ctx, a, "INBOX", storage.Page{Items: page.Items, More: page.More, Validity: page.Validity}, offset == 0); e != nil {
			t.Fatal(e)
		}
	}
	p, err := db.Load(ctx, a, "INBOX", 0, -1)
	if err != nil || len(p.Items) != 2 || p.Items[0].Subject != "new" || !p.Items[0].HasAttachments || !strings.Contains(p.Items[0].From, "alice") {
		t.Fatal(p, err)
	}
	s := p.Items[0]
	raw, err := c.PeekRaw(ctx, a, "INBOX", s)
	if err != nil || changed || db.PutBody(ctx, a, "INBOX", s, raw) != nil {
		t.Fatal("read changed flags or cache failed", err)
	}
	syncFolder := func() protocol.SyncChanges {
		t.Helper()
		state, _, e := db.State(ctx, a, "INBOX")
		if e != nil {
			t.Fatal(e)
		}
		d, e := c.Sync(ctx, a, "INBOX", state, 1)
		if e != nil {
			t.Fatal(e)
		}
		if e = db.ApplySync(ctx, a, "INBOX", d); e != nil {
			t.Fatal(e)
		}
		return d
	}
	if d := syncFolder(); !d.ResetFolder || !d.More {
		t.Fatal(d)
	}
	if p, e := db.LoadFolder(ctx, a, "INBOX"); e != nil || !p.More || len(p.Items) != 2 {
		t.Fatal("incomplete round pruned previous view", e)
	}
	db.Close()
	db, err = storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	c.IDs = db
	if d := syncFolder(); d.More || d.ResetFolder || d.Cursor == "" {
		t.Fatal("nextLink not restored", d)
	}
	p, err = db.Load(ctx, a, "INBOX", 0, -1)
	if err != nil || len(p.Items) != 1 || p.Items[0].UID != s.UID || !p.Items[0].Cached {
		t.Fatal("refresh lost cached body or retained removed row", err)
	}
	if err = c.SetSeen(ctx, a, "INBOX", s, true); err != nil || !changed {
		t.Fatal(err)
	}
	if err = c.Move(ctx, a, "INBOX", s, "archiveId"); err != nil || !moved {
		t.Fatal(err)
	}
	if d := syncFolder(); len(d.Added) != 1 || d.Added[0].GraphFolder != "archiveId" {
		t.Fatal("move resolved as deletion", d)
	}
	if d := syncFolder(); len(d.Added)+len(d.Removed) != 0 {
		t.Fatal("stale tombstone", d)
	}
	if p, e := db.LoadFolder(ctx, a, "INBOX"); e != nil || len(p.Items) != 0 {
		t.Fatal(p, e)
	}
	if p, e := db.LoadFolder(ctx, a, "archiveId"); e != nil || len(p.Items) != 1 || p.Items[0].UID != s.UID || !p.Items[0].Cached {
		t.Fatal(p, e)
	}
	if body, e := db.Body(ctx, a, "archiveId", s); e != nil || string(body) != string(raw) {
		t.Fatal("move lost body", e)
	}
	expired := protocol.SyncState{Cursor: "https://graph.microsoft.com/v1.0/me/mailFolders/INBOX/messages/delta?$deltatoken=expired"}
	if d, e := c.Sync(ctx, a, "INBOX", expired, 1); e != nil || !d.ResetFolder || !d.More {
		t.Fatal("expired delta", d, e)
	}
	delivery, err := c.Send(ctx, a, a.DefaultSender(), mail.Draft{To: "test@example.org", Bcc: "hidden@example.org", Body: "example"})
	if err != nil || !sent || !delivery.Accepted || len(delivery.Raw) != 0 {
		t.Fatal(err)
	}
	if _, err = c.Deliver(ctx, a, account.Identity{ID: "relay", AccountID: a.ID}, mail.Draft{}); err == nil || !strings.Contains(err.Error(), "副本") {
		t.Fatal("independent identity must confirm sent-copy handling", err)
	}
	invalid = true
	if _, err = c.ListPage(ctx, a, "INBOX", 0, 2); err == nil {
		t.Fatal("untrusted next link accepted")
	}
	s.RemoteID = "different"
	if _, err = c.PeekRaw(ctx, a, "INBOX", s); !errors.Is(err, protocol.ErrInvalidTarget) {
		t.Fatal(err)
	}
}
