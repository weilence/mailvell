package integration_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail/operations"
	mailsync "github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

// Measure contention without requiring either serialization or parallelism.
func TestTwoAccountSync(t *testing.T) {
	tlsConfig, roots := testutil.TLS()
	secrets := testutil.Secrets{}
	cfg := mc.Config{}
	servers := map[string]*imapmock.Server{}
	for _, id := range []string{"slow", "fast"} {
		srv, err := imapmock.Start(imapmock.Options{TLSConfig: tlsConfig})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(srv.Close)
		servers[id] = srv
		srv.Append("INBOX", imapmock.NewMessage(id, "body"))
		secrets[account.AccountSecret(id)] = "test"
		cfg.Accounts = append(cfg.Accounts, account.Account{ID: id, Email: id + "@example.org", Incoming: endpoint(t, srv.Addr(), id, false)})
	}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	cache := func() *storage.Cache { return disk }
	client := func() mc.Client { return mc.Client{Roots: roots, Secrets: secrets} }
	queue := operations.New(operations.Options{Cache: cache, Client: client, Config: cfg})
	defer queue.Stop()
	ctx := deadline(t)
	events := make(chan mailsync.Event, 16)
	coord := mailsync.New(mailsync.Options{Config: cfg, Cache: cache, Client: client, Queue: queue, Events: func(e mailsync.Event) {
		switch e.(type) {
		case mailsync.FolderUpdateEvent, mailsync.FolderErrorEvent:
			select {
			case events <- e:
			case <-ctx.Done():
			}
		}
	}})
	defer coord.Stop()
	fetching := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	pause := sync.OnceFunc(func() {
		close(fetching)
		select {
		case <-release:
		case <-ctx.Done():
		}
	})
	servers["slow"].SetHook(func(command string) error {
		if strings.Contains(strings.ToUpper(command), "FETCH ") {
			pause()
		}
		return nil
	})
	coord.Request("slow", "INBOX", mailsync.Request{})
	select {
	case <-fetching:
	case <-ctx.Done():
		t.Fatal("slow account did not reach FETCH", servers["slow"].Commands())
	}
	start := time.Now()
	coord.Request("fast", "INBOX", mailsync.Request{})
	time.AfterFunc(150*time.Millisecond, unblock)
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case event := <-events:
			switch e := event.(type) {
			case mailsync.FolderErrorEvent:
				t.Fatal(e.Account.ID, e.Err)
			case mailsync.FolderUpdateEvent:
				if len(e.Items) != 1 || e.Items[0].Subject != e.Account.ID {
					t.Fatalf("wrong result for %s: %v", e.Account.ID, e.Items)
				}
				seen[e.Account.ID] = true
				t.Logf("%s completed after %v", e.Account.ID, time.Since(start))
			}
		case <-ctx.Done():
			t.Fatal("incomplete sync", seen)
		}
	}
}
