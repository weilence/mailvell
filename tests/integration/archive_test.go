package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/outbox"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestPendingArchiveStackAndRestore(t *testing.T) {
	dir := t.TempDir()
	disk, err := mailcache.Open(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ac := mc.Account{ID: "work", Name: "Work", Email: "work@example.org"}
	identity := ac.DefaultSender()
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	id, err := disk.QueueSent(t.Context(), ac, identity, []byte("raw"))
	if err != nil {
		t.Fatal(err)
	}
	service := outbox.New(outbox.Options{
		Cache:  func() *mailcache.Cache { return disk },
		Config: cfg,
	})
	defer service.Stop()
	if err := service.RestorePending(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := service.Pending()
	if got == nil || got.ID != id || got.Account.ID != ac.ID || got.Identity.ID != identity.ID {
		t.Fatalf("restored pending archive = %+v", got)
	}
	if !service.HasPending() {
		t.Fatal("restored archive did not register")
	}
	// A session-only copy is stacked on top of the durable copy.
	service.RecordArchiveFailure("", ac, identity, []byte("memory"))
	top := service.Pending()
	if top == nil || top.ID != "" || string(top.Raw) != "memory" {
		t.Fatalf("session pending archive = %+v", top)
	}
}

func TestArchiveRetryAfterRestart(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}}, false, "INBOX")
	ac, client := mailbox(t, srv)
	ac.SentFolder = "Sent"
	dir := t.TempDir()
	ctx := deadline(t)
	var wire <-chan string
	ac.Outgoing, wire = smtpSink(t, srv.TLS, true, "out")
	withMailbox(t, dir, ac, client, func(_ *mailcache.Cache, service *outbox.Service) {
		result, err := service.Deliver(ctx, ac, ac.DefaultSender(), mc.Draft{To: "recipient@example.org", Subject: "Once", Body: "Archive me"})
		if err != nil || result.ID == "" || result.ArchiveErr == nil {
			t.Fatal("expected accepted message with durable pending copy", err, result.ArchiveErr)
		}
		if raw := <-wire; !strings.Contains(raw, "Subject: Once") {
			t.Fatal("SMTP payload missing")
		}
	})
	// The one-shot SMTP listener is now closed. Reopening the cache and
	// retrying the copy must succeed with IMAP alone.
	if err := srv.User.Create("Sent", nil); err != nil {
		t.Fatal(err)
	}
	withMailbox(t, dir, ac, client, func(disk *mailcache.Cache, service *outbox.Service) {
		if err := service.RestorePending(ctx); err != nil || !service.HasPending() {
			t.Fatal("pending copy lost", err)
		}
		if err := service.RetryArchive(ctx); err != nil {
			t.Fatal(err)
		}
		if err := service.RetryArchive(ctx); err != nil {
			t.Fatal(err)
		}
		pending, err := disk.PendingSent(ctx, mc.Config{Accounts: []mc.Account{ac}})
		if err != nil || len(pending) != 0 || service.HasPending() {
			t.Fatal("pending copy not cleared", err)
		}
		items, err := client.List(ctx, ac, "Sent", 0, 100)
		if err != nil || len(items) != 1 || items[0].Subject != "Once" {
			t.Fatal("expected exactly one archived message", items, err)
		}
	})
}
