package auth_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestGoogleProtocolCacheRoundTrip(t *testing.T) {
	ctx := t.Context()
	cache, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	api := account.Account{ID: "same", Email: "user@example.org", Grant: oauth.Grant{Provider: oauth.Google, Protocol: account.Gmail, ID: "first"}}
	standard := api
	standard.Grant = oauth.Grant{Provider: oauth.Google, Protocol: account.IMAP, ID: "second"}
	standard.Incoming = account.Endpoint{Host: "imap.gmail.com", Port: "993", Username: api.Email, Security: "TLS"}
	store := func(ac account.Account, subject string) {
		t.Helper()
		p := storage.Page{Validity: 1, Items: []mail.Summary{{UID: 1, Validity: 1, Subject: subject}}}
		if ac.Protocol() == account.Gmail {
			p.Cursor = "1"
			p.Items[0].RemoteID = "a1"
			p.Items[0].Labels = "INBOX"
		}
		if err := cache.StorePage(ctx, ac, "INBOX", p, true); err != nil {
			t.Fatal(err)
		}
	}
	store(api, "api")
	if p, err := cache.LoadFolder(ctx, standard, "INBOX"); !errors.Is(err, sql.ErrNoRows) || len(p.Items) != 0 {
		t.Fatal("shared protocol cache", err)
	}
	store(standard, "imap")
	api.Grant.ID = "third"
	for _, ac := range []account.Account{api, standard} {
		p, err := cache.LoadFolder(ctx, ac, "INBOX")
		want := "api"
		if ac.Protocol() == account.IMAP {
			want = "imap"
		}
		if err != nil || len(p.Items) != 1 || p.Items[0].Subject != want {
			t.Fatal("missing protocol cache", err)
		}
	}
}

func TestSwitchRequiresEmptyMailboxQueue(t *testing.T) {
	ctx := t.Context()
	cache, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	a := account.Account{ID: "one", Email: "test@example.org"}
	check := func(blocked bool) {
		t.Helper()
		if got, err := cache.HasPendingWork(ctx, a); err != nil || got != blocked {
			t.Fatalf("pending=%v want=%v err=%v", got, blocked, err)
		}
		if got, err := cache.HasPendingWork(ctx, account.Account{ID: "two"}); err != nil || got {
			t.Fatal("unexpected pending work on another account", err)
		}
	}
	check(false)
	op, err := cache.EnqueueOperation(ctx, a, "INBOX", mail.Summary{UID: 1, Validity: 1}, storage.ActionSeen, "true")
	if err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = cache.FailOperation(ctx, op, "synthetic"); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = cache.AbandonOperation(ctx, op.Seq); err != nil {
		t.Fatal(err)
	}
	check(false)
	id, err := cache.QueueSent(ctx, a, a.DefaultSender(), []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	check(true)
	if err = cache.FinishSent(ctx, id); err != nil {
		t.Fatal(err)
	}
	check(false)
}
