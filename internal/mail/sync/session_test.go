package mailsync

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

type unchangedGraphSession struct{ protocol.MailboxSession }

func (unchangedGraphSession) Sync(context.Context, string, protocol.SyncState, uint32) (protocol.SyncChanges, error) {
	return protocol.SyncChanges{Validity: 1, Cursor: "next"}, nil
}

func TestGraphUnchangedFinishesCheck(t *testing.T) {
	ac := account.Account{ID: "graph", Grant: oauth.Grant{ID: "grant", Protocol: account.Graph, Provider: oauth.Outlook}}
	db, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplySync(t.Context(), ac, "RSS", protocol.SyncChanges{Validity: 1, Cursor: "first"}); err != nil {
		t.Fatal(err)
	}
	var result Event
	c := New(Options{Config: mc.Config{Accounts: []account.Account{ac}}, Cache: func() *storage.Cache { return db },
		Events: func(ev Event) { result = ev }})
	defer c.Stop()
	w := accountSyncWorker{coord: c, ctx: c.ctx, accountID: ac.ID, session: unchangedGraphSession{},
		foldersAt: time.Now(), states: map[string]*folderSyncState{}}
	w.execute("RSS", folderSyncRequest{})
	if e, ok := result.(FolderUnchangedEvent); !ok || e.Folder != "RSS" || e.Account.ID != ac.ID {
		t.Fatalf("unexpected completion %#v", result)
	}
}

func TestJobTimeoutIncludesSessionOpen(t *testing.T) {
	// Accept TCP at the OS level but never answer the TLS handshake.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{ID: "local", Incoming: account.Endpoint{Host: host, Port: port, Security: "TLS", Username: "user"}}
	c := New(Options{Client: func() mc.Client { return mc.Client{Secrets: testutil.Secrets{ac.SecretKey(): "test"}} }})
	defer c.Stop()
	parent, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	w := accountSyncWorker{coord: c, ctx: parent}
	job, stop := context.WithTimeout(parent, 100*time.Millisecond)
	defer stop()
	if err := w.newSession(job, ac); !errors.Is(err, context.DeadlineExceeded) || parent.Err() != nil {
		t.Fatalf("session open did not respect the job timeout: %v", err)
	}
}
