package integration_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestIncrementalSync(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX", "Archive")
	u := srv.User
	for j := 0; j < 3; j++ {
		raw := fmt.Sprintf("From: sender%d@example.org\r\nSubject: Mail %d\r\nContent-Type: text/plain\r\n\r\nBody %d", j, j, j)
		if _, err := u.Append("INBOX", strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	a := account.Account{ID: "a", Email: "user@example.org", Incoming: endpoint(t, srv.Addr, "user", false)}
	c := mc.Client{Secrets: testutil.Secrets{account.AccountSecret(a.ID): "test"}, Roots: srv.Roots}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	items, err := c.List(ctx, a, "INBOX", 0, 100)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if err = disk.StorePage(ctx, a, "INBOX", storage.Page{Items: items, Validity: items[0].Validity}, true); err != nil {
		t.Fatal(err)
	}
	state, ok, err := disk.State(ctx, a, "INBOX")
	if err != nil || !ok || !slices.Equal(state.UIDs, []mail.LocalID{items[2].UID, items[1].UID, items[0].UID}) {
		t.Fatal("invalid cache baseline", state, err)
	}
	changes, err := c.Sync(ctx, a, "INBOX", state, 100)
	if err != nil || changes.Full || len(changes.Added) != 0 || len(changes.Removed) != 0 || changes.More || len(changes.Existing) != 3 {
		t.Fatalf("unchanged mailbox reported changes: %+v %v", changes, err)
	}
	for uid, seen := range changes.Existing {
		if seen {
			t.Fatalf("unchanged message %d reported seen", uid)
		}
	}

	// Read one message in another client, move another and add a new one.
	if err = c.SetSeen(ctx, a, "INBOX", items[1], true); err != nil {
		t.Fatal(err)
	}
	if err = c.Move(ctx, a, "INBOX", items[2], "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Append("INBOX", strings.NewReader("From: new@example.org\r\nSubject: Fresh\r\nContent-Type: text/plain\r\n\r\nNew body"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	changes, err = c.Sync(ctx, a, "INBOX", state, 100)
	if err != nil || changes.Full || len(changes.Added) != 1 || len(changes.Removed) != 1 {
		t.Fatalf("incremental changes: %+v %v", changes, err)
	}
	added := changes.Added[0]
	if added.Subject != "Fresh" || added.Seen || !strings.Contains(added.From, "new@example.org") || len(changes.Existing) != 2 {
		t.Fatalf("wrong added message: %+v %+v", added, changes.Existing)
	}
	if seen, ok := changes.Existing[items[1].UID]; !ok || !seen {
		t.Fatalf("flag change missing: %+v", changes.Existing)
	}
	if seen, ok := changes.Existing[items[0].UID]; !ok || seen {
		t.Fatalf("unchanged flag missing: %+v", changes.Existing)
	}
	if changes.Removed[0] != items[2].UID {
		t.Fatalf("removed UID: %+v", changes.Removed)
	}
	if changes.More {
		t.Fatal("complete cache reported older messages")
	}

	if err = disk.ApplySync(ctx, a, "INBOX", changes); err != nil {
		t.Fatal(err)
	}
	page, err := disk.LoadFolder(ctx, a, "INBOX")
	if err != nil || len(page.Items) != 3 || page.Items[0].UID != added.UID || page.Items[1].UID != items[0].UID || page.Items[2].UID != items[1].UID || !page.Items[2].Seen {
		t.Fatal("delta not reflected in local cache", page, err)
	}

	// A cache holding only the newest message still knows older mail exists.
	partial, err := c.Sync(ctx, a, "INBOX", protocol.SyncState{Validity: state.Validity, UIDs: []mail.LocalID{added.UID}}, 100)
	if err != nil || partial.Full || len(partial.Added) != 0 || !partial.More {
		t.Fatalf("partial cache: %+v %v", partial, err)
	}

	// A changed UIDVALIDITY and a burst larger than the limit require a full
	// page refresh instead of an incremental update.
	if full, err := c.Sync(ctx, a, "INBOX", protocol.SyncState{Validity: state.Validity + 1, UIDs: state.UIDs}, 100); err != nil || !full.Full {
		t.Fatalf("validity change: %+v %v", full, err)
	}
	for j := 0; j < 2; j++ {
		raw := fmt.Sprintf("From: burst%d@example.org\r\nSubject: Burst %d\r\nContent-Type: text/plain\r\n\r\nBurst", j, j)
		if _, err := u.Append("INBOX", strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	next := state
	next.UIDs = []mail.LocalID{items[1].UID, items[0].UID, added.UID}
	if full, err := c.Sync(ctx, a, "INBOX", next, 1); err != nil || !full.Full {
		t.Fatalf("burst over limit: %+v %v", full, err)
	}
	if burst, err := c.Sync(ctx, a, "INBOX", next, 2); err != nil || burst.Full || len(burst.Added) != 2 || len(burst.Removed) != 0 {
		t.Fatalf("burst within limit: %+v %v", burst, err)
	}
}
