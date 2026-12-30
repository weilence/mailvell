package storage

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

func openTest(t *testing.T, dir string) *Cache {
	t.Helper()
	c, err := Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenCurrentIsolatesUnsupportedSchema(t *testing.T) {
	dir := t.TempDir()
	original := openTest(t, dir)
	_, err := original.db.Exec("PRAGMA user_version=7")
	must(t, err)
	must(t, original.Close())

	a := account.Account{ID: "test"}
	c, err := OpenCurrent(dir, testutil.Keys)
	must(t, err)
	must(t, c.StorePage(t.Context(), a, "INBOX", Page{Folders: []mail.Folder{{Name: "Archive"}}}, true))
	must(t, c.Close())
	if _, err := Open(dir, testutil.Keys); !errors.Is(err, ErrSchema) {
		t.Fatalf("original schema replaced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache-v6", "mail.db")); err != nil {
		t.Fatalf("isolated cache-v6 database missing: %v", err)
	}
	c, err = OpenCurrent(dir, testutil.Keys)
	must(t, err)
	defer c.Close()
	folders, err := c.Folders(t.Context(), a)
	must(t, err)
	if len(folders) != 1 || folders[0].Name != "Archive" {
		t.Fatal(folders)
	}
}

func TestOpenCurrentPreservesOldV5Cache(t *testing.T) {
	dir := t.TempDir()
	old := openTest(t, dir)
	_, err := old.db.Exec("PRAGMA user_version=5")
	must(t, err)
	must(t, old.Close())
	current, err := OpenCurrent(dir, testutil.Keys)
	must(t, err)
	defer current.Close()
	if _, err := os.Stat(filepath.Join(dir, "cache-v6", "mail.db")); err != nil {
		t.Fatalf("cache-v6 was not created: %v", err)
	}
	kept, err := Open(filepath.Join(dir, "cache-v6"), testutil.Keys)
	must(t, err)
	must(t, kept.Close())
	if _, err := os.Stat(filepath.Join(dir, "mail.db")); err != nil {
		t.Fatalf("old database disappeared: %v", err)
	}
}

func TestPendingSentReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := account.Account{ID: "a", Email: "user@example.org"}
	i := account.Identity{ID: "smtp", Email: "alias@example.org", AccountID: a.ID}
	cfg := mc.Config{Accounts: []account.Account{a}, Identities: []account.Identity{i}}
	c := openTest(t, dir)
	raw := []byte("Message-ID: <test@example.org>\r\n\r\nbody")
	id, err := c.QueueSent(ctx, a, i, raw)
	must(t, err)
	must(t, c.Close())
	c = openTest(t, dir)
	must(t, c.Trim(ctx))
	pending, err := c.PendingSent(ctx, cfg)
	must(t, err)
	if len(pending) != 1 || pending[0].ID != id {
		t.Fatal("missing persisted job")
	}
	other := a
	other.Incoming.Username = "another"
	if _, err = c.SentBytes(ctx, id, other, i); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrong target allowed")
	}
	got, err := c.SentBytes(ctx, id, a, i)
	must(t, err)
	if !bytes.Equal(got, raw) {
		t.Fatal("archive changed")
	}
	must(t, c.FinishSent(ctx, id))
	pending, err = c.PendingSent(ctx, cfg)
	must(t, err)
	if len(pending) != 0 {
		t.Fatal("completed archive remained queued")
	}
	_, err = c.db.Exec("PRAGMA user_version=100")
	must(t, err)
	must(t, c.Close())
	if newer, err := Open(dir, testutil.Keys); err == nil {
		newer.Close()
		t.Fatal("unsupported schema opened")
	}
}
func TestStaleWriteCleanup(t *testing.T) {
	c := openTest(t, t.TempDir())
	ctx := t.Context()
	a := account.Account{ID: "a"}
	s := mail.Summary{Validity: 2, UID: 1}
	raw := []byte("orphan")
	if err := c.PutBody(ctx, a, "INBOX", s, raw); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	path, err := c.path(digest(raw))
	must(t, err)
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan after stale write")
	}
	if _, err = c.path("../../outside"); err == nil {
		t.Fatal("invalid path accepted")
	}
}

func TestSchemaVersion(t *testing.T) {
	c := openTest(t, t.TempDir())
	var version int
	must(t, c.db.QueryRow("PRAGMA user_version").Scan(&version))
	if version != 6 {
		t.Fatalf("schema version %d, want 6", version)
	}
}

func TestDeleteAccountCache(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	a, b := quotaAccount("a"), quotaAccount("b")
	old := a
	old.Incoming.Host = "previous.example.org"
	must(t, c.RememberScope(ctx, old))
	s := mail.Summary{UID: 1, Validity: 3, Subject: "test"}
	raw := rawMail(t, "shared")
	for _, ac := range []account.Account{a, b, old} {
		must(t, c.StorePage(ctx, ac, "INBOX", Page{Items: []mail.Summary{s}}, true))
		body := raw
		if ac.Incoming.Host == old.Incoming.Host {
			body = rawMail(t, "previous")
		}
		must(t, c.PutBody(ctx, ac, "INBOX", s, body))
	}
	must(t, c.Close())
	c = openTest(t, dir)
	must(t, c.DeleteAccountCache(ctx, a))
	for _, ac := range []account.Account{a, old} {
		if _, err := c.LoadFolder(ctx, ac, "INBOX"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("deleted account still cached")
		}
	}
	got, err := c.Body(ctx, b, "INBOX", s)
	must(t, err)
	if !bytes.Equal(got, raw) || objectCount(t, c) != 1 {
		t.Fatal("shared object lost or orphan retained")
	}
}
