package imap_test

import (
	"testing"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestSyncFillsMissingThreadReferences(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "CONDSTORE"}, OmitEnvelopeInReplyTo: true})
	srv.CreateFolder("INBOX")
	msg := imapmock.NewMessage("A reply", "Cached body")
	msg.MessageID = "<reply@example.org>"
	msg.InReplyTo = "<parent@example.org>"
	msg.References = "<first@example.org> <parent@example.org>"
	msg.From = `"Example via list" <list@example.org>`
	msg.EnvelopeFrom = `"\"Example via list\"" <list@example.org>`
	msg.ReplyTo = "author@example.org, alternate@example.org"
	msg.Sender = "list-owner@example.org"
	msg.ListID = "Example <dev.example.org>"
	msg.ListPost = "<mailto:dev@example.org>"
	msg.ListUnsubscribe = "<mailto:unsubscribe@example.org>"
	srv.Append("INBOX", msg)
	ctx := t.Context()
	page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
	if err != nil || len(page.Items) != 1 || page.Items[0].Thread.References != "first@example.org parent@example.org" || page.Items[0].Parent != "parent@example.org" || !page.Items[0].Headers.Complete {
		t.Fatal(page, err)
	}
	if codec.AddressDisplay(page.Items[0].From, true) != "Example via list <list@example.org>" ||
		page.Items[0].Headers.ListPostAddress() != "dev@example.org" || page.Items[0].Headers.Sender == "" ||
		codec.AddressDisplay(page.Items[0].ReplyTo, false) != "author@example.org, alternate@example.org" {
		t.Fatal(page.Items[0])
	}
	page.Items[0].From = msg.EnvelopeFrom
	page.Items[0].Thread = mail.ThreadHeaders{}
	page.Items[0].Headers = mail.MessageHeaders{}
	page.Items[0].Parent = ""
	page.Items[0].MessageID = ""
	cache, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	if err := cache.StorePage(ctx, ac, "INBOX", storage.Page{
		Items: page.Items, Validity: page.Validity, UIDNext: page.UIDNext, HighestModSeq: page.HighestModSeq,
	}, true); err != nil {
		t.Fatal(err)
	}
	if err := cache.PutBody(ctx, ac, "INBOX", page.Items[0], msg.Raw); err != nil {
		t.Fatal(err)
	}
	state, ok, err := cache.State(ctx, ac, "INBOX")
	if !ok || err != nil || len(state.HeaderUIDs) != 1 {
		t.Fatal(state, ok, err)
	}
	srv.ResetCommands()
	changes, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Headers) != 1 || len(changes.Added) != 0 || srv.CommandCount("UID FETCH") != 1 {
		t.Fatal(changes, srv.Commands())
	}
	if err := cache.ApplySync(ctx, ac, "INBOX", changes); err != nil {
		t.Fatal(err)
	}
	cached, err := cache.LoadFolder(ctx, ac, "INBOX")
	if err != nil || len(cached.Items) != 1 || !cached.Items[0].Cached || cached.Items[0].Seen ||
		cached.Items[0].Thread.References != "first@example.org parent@example.org" || cached.Items[0].Parent != "parent@example.org" || cached.Items[0].MessageID != "reply@example.org" || codec.AddressDisplay(cached.Items[0].From, true) != "Example via list <list@example.org>" || cached.Items[0].Headers.ListPostAddress() != "dev@example.org" {
		t.Fatal(cached, err)
	}
	state, ok, err = cache.State(ctx, ac, "INBOX")
	if !ok || err != nil || len(state.HeaderUIDs) != 0 {
		t.Fatal(state, ok, err)
	}
}

func TestThreadListPageUsesInReplyToWithoutReferences(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1"}, OmitEnvelopeInReplyTo: true})
	srv.CreateFolder("INBOX")
	for _, id := range []string{"first@example.org", "second@example.org"} {
		msg := imapmock.NewMessage("The same subject", "A notification")
		msg.MessageID = "<" + id + ">"
		msg.InReplyTo = "<missing-root@example.org>"
		srv.Append("INBOX", msg)
	}
	page, err := client.ListPage(t.Context(), ac, "INBOX", 0, 100)
	if err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
	for _, item := range page.Items {
		if item.Parent != "missing-root@example.org" || item.Thread.References != "" || !item.Headers.Complete || item.MessageID == "" {
			t.Fatal(item)
		}
		if item.Seen {
			t.Fatal("header fetch marked a message read")
		}
	}
}
