package auth_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/outbox"
)

func TestGoogleProtocolCacheRoundTrip(t *testing.T) {
	ctx := t.Context()
	cache, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	api := mc.Account{ID: "same", Email: "user@example.org", Grant: mailauth.Grant{Provider: mailauth.Google, Protocol: mc.Gmail, ID: "first"}}
	standard := api
	standard.Grant = mailauth.Grant{Provider: mailauth.Google, Protocol: mc.IMAP, ID: "second"}
	standard.Incoming = mc.Endpoint{Host: "imap.gmail.com", Port: "993", Username: api.Email, Security: "TLS"}
	store := func(ac mc.Account, subject string) {
		t.Helper()
		p := mailcache.Page{Validity: 1, Items: []mc.Summary{{UID: 1, Validity: 1, Subject: subject}}}
		if ac.Protocol() == mc.Gmail {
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
	for _, ac := range []mc.Account{api, standard} {
		p, err := cache.LoadFolder(ctx, ac, "INBOX")
		want := "api"
		if ac.Protocol() == mc.IMAP {
			want = "imap"
		}
		if err != nil || len(p.Items) != 1 || p.Items[0].Subject != want {
			t.Fatal("missing protocol cache", err)
		}
	}
}

func TestSwitchRequiresEmptyMailboxQueue(t *testing.T) {
	ctx := t.Context()
	cache, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	queue := outbox.New(outbox.Options{Cache: func() *mailcache.Cache { return cache }})
	a := mc.Account{ID: "one", Email: "test@example.org"}
	check := func(blocked bool) {
		t.Helper()
		if err := queue.CheckProtocolSwitch(ctx, a); (err != nil) != blocked {
			t.Fatalf("blocked=%v, err=%v", blocked, err)
		}
		if err := queue.CheckProtocolSwitch(ctx, mc.Account{ID: "two"}); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	op, err := cache.EnqueueOperation(ctx, a, "INBOX", mc.Summary{UID: 1, Validity: 1}, mailcache.ActionSeen, "true")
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
