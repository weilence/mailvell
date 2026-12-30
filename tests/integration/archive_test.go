package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/delivery"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func withDelivery(t *testing.T, dir string, client mc.Client, run func(*storage.Cache, *delivery.Service)) {
	t.Helper()
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	run(disk, delivery.New(func() *storage.Cache { return disk }, func() mc.Client { return client }))
}

func TestPendingArchiveStackAndRestore(t *testing.T) {
	dir := t.TempDir()
	disk, err := storage.Open(filepath.Join(dir, "cache"), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ac := account.Account{ID: "work", Name: "Work", Email: "work@example.org"}
	identity := ac.DefaultSender()
	cfg := mc.Config{Accounts: []account.Account{ac}}
	id, err := disk.QueueSent(t.Context(), ac, identity, []byte("raw"))
	if err != nil {
		t.Fatal(err)
	}
	service := delivery.New(func() *storage.Cache { return disk }, func() mc.Client { return mc.Client{} })
	if err := service.RestorePending(t.Context(), cfg); err != nil {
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

func TestArchiveRetryRequiresOriginalMailboxAndSender(t *testing.T) {
	for _, durable := range []bool{false, true} {
		name := "memory"
		if durable {
			name = "disk"
		}
		t.Run(name, func(t *testing.T) {
			srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}}, false, "INBOX", "Sent")
			ac, client := mailbox(t, srv)
			sender := account.Identity{ID: "alias", AccountID: ac.ID, Email: "alias@example.org", SentFolder: "Sent"}
			cfg := mc.Config{Accounts: []account.Account{ac}, Identities: []account.Identity{sender}}
			ctx := deadline(t)
			raw, _, err := codec.BuildMessage(sender, mail.Draft{To: "recipient@example.org", Subject: "Pending", Body: "Test"})
			if err != nil {
				t.Fatal(err)
			}
			withDelivery(t, t.TempDir(), client, func(db *storage.Cache, service *delivery.Service) {
				var id string
				if durable {
					id, err = db.QueueSent(ctx, ac, sender, raw)
					if err != nil {
						t.Fatal(err)
					}
				}
				service.RecordArchiveFailure(id, ac, sender, raw)
				other := ac
				other.Email = "replacement@example.org"
				renamed := ac
				renamed.Incoming.Username = "other"
				for _, changed := range []mc.Config{
					{Accounts: []account.Account{other}, Identities: cfg.Identities},
					{Accounts: []account.Account{renamed}, Identities: cfg.Identities},
					{Accounts: cfg.Accounts},
					{},
				} {
					if err := service.RetryArchive(ctx, changed); err == nil || !service.HasPending() {
						t.Fatal("retry must reject a changed mailbox or missing sender and keep the copy")
					}
				}
				items, err := client.List(ctx, ac, "Sent", 0, 100)
				if err != nil || len(items) != 0 {
					t.Fatal("unexpected archive before restoring configuration", err)
				}
				if err := service.RetryArchive(ctx, cfg); err != nil || service.HasPending() {
					t.Fatal("retry with original configuration", err)
				}
				items, err = client.List(ctx, ac, "Sent", 0, 100)
				if err != nil || len(items) != 1 {
					t.Fatal("expected one archived copy", err)
				}
			})
		})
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
	withDelivery(t, dir, client, func(_ *storage.Cache, service *delivery.Service) {
		result, err := service.Deliver(ctx, ac, ac.DefaultSender(), mail.Draft{To: "recipient@example.org", Subject: "Once", Body: "Archive me"})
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
	withDelivery(t, dir, client, func(disk *storage.Cache, service *delivery.Service) {
		cfg := mc.Config{Accounts: []account.Account{ac}}
		if err := service.RestorePending(ctx, cfg); err != nil || !service.HasPending() {
			t.Fatal("pending copy lost", err)
		}
		if err := service.RetryArchive(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		if err := service.RetryArchive(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		pending, err := disk.PendingSent(ctx, mc.Config{Accounts: []account.Account{ac}})
		if err != nil || len(pending) != 0 || service.HasPending() {
			t.Fatal("pending copy not cleared", err)
		}
		items, err := client.List(ctx, ac, "Sent", 0, 100)
		if err != nil || len(items) != 1 || items[0].Subject != "Once" {
			t.Fatal("expected exactly one archived message", items, err)
		}
	})
}
