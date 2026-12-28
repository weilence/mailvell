package imap_test

import (
	"testing"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestSyncFillsMissingConversationReferences(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "CONDSTORE"}})
	srv.CreateFolder("INBOX")
	msg := imapmock.NewMessage("A reply", "Cached body")
	msg.References = "<first@example.org> <parent@example.org>"
	srv.Append("INBOX", msg)
	ctx := t.Context()
	page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
	if err != nil || len(page.Items) != 1 || page.Items[0].Thread.References != "first@example.org parent@example.org" {
		t.Fatal(page, err)
	}
	page.Items[0].Thread = mc.ThreadHeaders{}
	cache, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	if err := cache.StorePage(ctx, ac, "INBOX", mailcache.Page{
		Items: page.Items, Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
	}, true); err != nil {
		t.Fatal(err)
	}
	if err := cache.PutBody(ctx, ac, "INBOX", page.Items[0], msg.Raw); err != nil {
		t.Fatal(err)
	}
	state, ok, err := cache.State(ctx, ac, "INBOX")
	if !ok || err != nil || len(state.ThreadUIDs) != 1 {
		t.Fatal(state, ok, err)
	}
	srv.ResetCommands()
	changes, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Thread) != 1 || len(changes.Added) != 0 || srv.CommandCount("UID FETCH") != 1 {
		t.Fatal(changes, srv.Commands())
	}
	if err := cache.ApplySync(ctx, ac, "INBOX", changes); err != nil {
		t.Fatal(err)
	}
	cached, err := cache.LoadFolder(ctx, ac, "INBOX")
	if err != nil || len(cached.Items) != 1 || !cached.Items[0].Cached || cached.Items[0].Seen ||
		cached.Items[0].Thread.References != "first@example.org parent@example.org" {
		t.Fatal(cached, err)
	}
	state, ok, err = cache.State(ctx, ac, "INBOX")
	if !ok || err != nil || len(state.ThreadUIDs) != 0 {
		t.Fatal(state, ok, err)
	}
}
