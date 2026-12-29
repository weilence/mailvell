package imap_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func startOperationServer(t *testing.T, caps imap.CapSet) (account.Account, mailcore.Client, *imapmemserver.User) {
	t.Helper()
	srv := imapmock.NewMemory(t, caps, false, "INBOX", "Archive")
	host, port, _ := net.SplitHostPort(srv.Addr)
	a := account.Account{ID: "a", Email: "user@example.org", Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	c := mailcore.Client{Secrets: testutil.Secrets{account.AccountSecret(a.ID): "test"}, Roots: srv.Roots}
	return a, c, srv.User
}

func TestExplicitSeenAndMove(t *testing.T) {
	a, c, u := startOperationServer(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}})
	imapmock.Append(t, u, "INBOX", "One", "Body")
	imapmock.Append(t, u, "INBOX", "Two", "Body")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	items, err := c.List(ctx, a, "INBOX", 0, 10)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	s := items[1]
	if s.Seen {
		t.Fatal("new message already seen")
	}
	if err = c.SetSeen(ctx, a, "INBOX", s, true); err != nil {
		t.Fatal(err)
	}
	items, err = c.List(ctx, a, "INBOX", 0, 10)
	if err != nil || len(items) != 2 || !items[1].Seen || items[0].Seen {
		t.Fatal("seen target not applied", items, err)
	}
	if err = c.SetSeen(ctx, a, "INBOX", s, true); err != nil {
		t.Fatal("marking an already seen message must be idempotent", err)
	}
	// The target is explicit: passing a stale Seen field cannot invert it.
	if err = c.SetSeen(ctx, a, "INBOX", s, false); err != nil {
		t.Fatal(err)
	}
	items, err = c.List(ctx, a, "INBOX", 0, 10)
	if err != nil || items[1].Seen {
		t.Fatal("seen target toggled from stale summary", items, err)
	}
	if err = c.SetSeen(ctx, a, "INBOX", items[1], false); err != nil {
		t.Fatal("setting an already unseen message must be idempotent", err)
	}
	if err = c.SetSeen(ctx, a, "INBOX", items[1], true); err != nil {
		t.Fatal(err)
	}
	current := items[1]
	bad := current
	bad.Validity++
	if err = c.SetSeen(ctx, a, "INBOX", bad, false); !errors.Is(err, protocol.ErrMailboxChanged) || !protocol.IsPermanent(err) {
		t.Fatalf("stale UIDVALIDITY must be permanent: %v", err)
	}
	if err = c.Move(ctx, a, "INBOX", bad, "Archive"); !errors.Is(err, protocol.ErrMailboxChanged) || !protocol.IsPermanent(err) {
		t.Fatalf("stale move validity must be permanent: %v", err)
	}
	if err = c.Move(ctx, a, "INBOX", current, "NoSuchFolder"); !errors.Is(err, protocol.ErrFolderMissing) || !protocol.IsPermanent(err) {
		t.Fatalf("missing destination must be permanent: %v", err)
	}
	if err = c.Move(ctx, a, "INBOX", current, "INBOX"); !errors.Is(err, protocol.ErrInvalidTarget) || !protocol.IsPermanent(err) {
		t.Fatalf("same-folder move must be permanent: %v", err)
	}
	// Missing source UIDs complete without side effects: this covers a retry
	// after the server already executed the same intent.
	missing := mail.Summary{UID: 99999, Validity: current.Validity}
	if err = c.SetSeen(ctx, a, "INBOX", missing, false); err != nil {
		t.Fatalf("missing source made seen permanent: %v", err)
	}
	if err = c.Move(ctx, a, "INBOX", missing, "Archive"); err != nil {
		t.Fatalf("missing source made move permanent: %v", err)
	}
	if err = c.Move(ctx, a, "INBOX", current, "Archive"); err != nil {
		t.Fatal(err)
	}
	archive, err := c.List(ctx, a, "Archive", 0, 10)
	if err != nil || len(archive) != 1 || !archive[0].Seen {
		t.Fatal("move lost the message or its flag", archive, err)
	}
	inbox, err := c.List(ctx, a, "INBOX", 0, 10)
	if err != nil || len(inbox) != 1 || inbox[0].UID != items[0].UID {
		t.Fatal("source after move", inbox, err)
	}
	if err = c.Move(ctx, a, "INBOX", current, "Archive"); err != nil {
		t.Fatalf("replaying a completed move must be a no-op: %v", err)
	}
	archive, err = c.List(ctx, a, "Archive", 0, 10)
	if err != nil || len(archive) != 1 {
		t.Fatal("replayed move duplicated the message", archive, err)
	}
	if err = c.SetSeen(ctx, a, "INBOX", current, false); err != nil {
		t.Fatalf("seen replay on a moved message must be a no-op: %v", err)
	}
	archive, err = c.List(ctx, a, "Archive", 0, 10)
	if err != nil || len(archive) != 1 || !archive[0].Seen {
		t.Fatal("no-op replay changed the moved message", archive, err)
	}
}

func TestMoveUnsupportedAndFallback(t *testing.T) {
	t.Run("unsupported is permanent", func(t *testing.T) {
		a, c, u := startOperationServer(t, imap.CapSet{imap.CapIMAP4rev1: {}})
		imapmock.Append(t, u, "INBOX", "One", "Body")
		items, err := c.List(t.Context(), a, "INBOX", 0, 10)
		if err != nil || len(items) != 1 {
			t.Fatal(items, err)
		}
		err = c.Move(t.Context(), a, "INBOX", items[0], "Archive")
		if !errors.Is(err, protocol.ErrUnsupportedMove) || !protocol.IsPermanent(err) {
			t.Fatalf("missing MOVE and UIDPLUS must be permanent: %v", err)
		}
		inbox, err := c.List(t.Context(), a, "INBOX", 0, 10)
		if err != nil || len(inbox) != 1 {
			t.Fatal("unsupported move changed the source", inbox, err)
		}
	})
	t.Run("UIDPLUS fallback", func(t *testing.T) {
		a, c, u := startOperationServer(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}})
		imapmock.Append(t, u, "INBOX", "One", "Body")
		items, err := c.List(t.Context(), a, "INBOX", 0, 10)
		if err != nil || len(items) != 1 {
			t.Fatal(items, err)
		}
		if err = c.Move(t.Context(), a, "INBOX", items[0], "Archive"); err != nil {
			t.Fatal(err)
		}
		inbox, err := c.List(t.Context(), a, "INBOX", 0, 10)
		if err != nil || len(inbox) != 0 {
			t.Fatal("fallback left the message in the source", inbox, err)
		}
		archive, err := c.List(t.Context(), a, "Archive", 0, 10)
		if err != nil || len(archive) != 1 {
			t.Fatal("fallback did not move the message", archive, err)
		}
	})
}
