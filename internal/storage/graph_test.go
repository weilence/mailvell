package storage

import (
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestGraphFolderCursorsAndSharedMoves(t *testing.T) {
	ctx := t.Context()
	db, err := Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ac := account.Account{ID: "one", Grant: oauth.Grant{ID: "grant", Protocol: account.Graph, Provider: oauth.Outlook}}
	local, err := db.LocalID(ctx, ac, "immutable")
	if err != nil {
		t.Fatal(err)
	}
	s := mail.Summary{GraphFolder: "INBOX", RemoteID: "immutable", UID: mail.LocalID(local), Validity: 1, Subject: "shared"}
	apply := func(folder, cursor string, added []mail.Summary, removed []mail.LocalID) {
		t.Helper()
		if e := db.ApplySync(ctx, ac, folder, protocol.SyncChanges{Validity: 1, Cursor: cursor, Added: added, Removed: removed}); e != nil {
			t.Fatal(e)
		}
	}
	apply("INBOX", "one", []mail.Summary{s}, nil)
	if err = db.PutBody(ctx, ac, "INBOX", s, []byte("Subject: shared\r\n\r\nexample")); err != nil {
		t.Fatal(err)
	}
	op, err := db.EnqueueOperation(ctx, ac, "INBOX", s, ActionMove, "archive")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CompleteOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	check := func(folder string, want int) {
		t.Helper()
		p, e := db.LoadFolder(ctx, ac, folder)
		if e != nil || len(p.Items) != want {
			t.Fatal(folder, p, e)
		}
		if want == 1 && (!p.Items[0].Cached || p.Items[0].GraphFolder != folder || p.Items[0].UID != s.UID) {
			t.Fatal(p)
		}
	}
	check("INBOX", 0)
	check("archive", 1)
	s.GraphFolder = "archive"
	apply("archive", "two", []mail.Summary{s}, nil)
	apply("INBOX", "three", nil, []mail.LocalID{s.UID})
	check("archive", 1)
	// A bad item after a valid removal must roll back both rows and cursor.
	err = db.ApplySync(ctx, ac, "archive", protocol.SyncChanges{Validity: 1, Cursor: "broken", Removed: []mail.LocalID{s.UID}, Added: []mail.Summary{{}}})
	if err == nil {
		t.Fatal("invalid page committed")
	}
	check("archive", 1)
	for folder, cursor := range map[string]string{"INBOX": "three", "archive": "two"} {
		state, ok, e := db.State(ctx, ac, folder)
		if e != nil || !ok || state.Cursor != cursor {
			t.Fatal(state, e)
		}
	}
	apply("archive", "four", nil, []mail.LocalID{s.UID})
	check("archive", 0)
}
