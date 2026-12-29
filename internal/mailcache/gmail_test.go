package mailcache

import (
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/protocol"
)

func TestGmailOneRowAcrossViewsAndHistoryReset(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "api", Email: "user@example.org", Grant: mailauth.Grant{Provider: mailauth.Google, ID: "grant"}}
	id, err := c.LocalID(ctx, a, "one")
	must(t, err)
	s := mail.Summary{UID: mail.LocalID(id), Validity: 1, RemoteID: "one", Labels: "INBOX Label_1 Label_10"}
	page := Page{Validity: 1, Cursor: "1", Items: []mail.Summary{s}, NextPage: "older"}
	for _, folder := range []string{"INBOX", "ALL", "Label_1"} {
		must(t, c.StorePage(ctx, a, folder, page, true))
	}
	var count int
	must(t, c.db.QueryRow("SELECT count(*) FROM messages").Scan(&count))
	if count != 1 {
		t.Fatal("expected one canonical message", count)
	}
	must(t, c.PutBody(ctx, a, "INBOX", s, []byte("Subject: Example\r\n\r\nBody")))
	check := func(folder string, want int) {
		t.Helper()
		p, err := c.LoadFolder(ctx, a, folder)
		must(t, err)
		if len(p.Items) != want || want == 1 && !p.Items[0].Cached {
			t.Fatal(folder, p)
		}
	}
	_, err = c.EnqueueOperation(ctx, a, "INBOX", s, ActionRemoveLabel, "Label_1")
	must(t, err)
	check("Label_1", 0)
	check("Label_10", 1)
	for _, label := range []string{"SPAM", "TRASH"} {
		changed := s
		changed.Labels += " " + label
		must(t, c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 1, Cursor: "2", Added: []mail.Summary{changed}}))
		check("ALL", 0)
		check("INBOX", 0)
		check("Label_1", 0)
		check(label, 1)
	}
	page.Reset = true
	page.Cursor = "3"
	must(t, c.StorePage(ctx, a, "ALL", page, true))
	state, ok, err := c.State(ctx, a, "INBOX")
	if err != nil || !ok || !state.NeedsPage || state.Cursor != "3" || state.NextPage != "" {
		t.Fatal(state, err)
	}
	check("ALL", 1)
	check("TRASH", 0)
	must(t, c.ApplySync(ctx, a, "ALL", protocol.SyncChanges{Validity: 1, Cursor: "4", Removed: []mail.LocalID{s.UID}}))
	check("ALL", 0)
	check("INBOX", 0)
	must(t, c.db.QueryRow("SELECT count(*) FROM gmail_labels").Scan(&count))
	if count != 0 {
		t.Fatal("orphaned label references", count)
	}
}
