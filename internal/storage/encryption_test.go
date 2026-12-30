package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestEncryptedProfile(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "缓存 # % &")
	config := t.TempDir()
	ring := testutil.Secrets{}
	keys, err := vault.Unlock(config, dir, ring)
	must(t, err)
	const marker = "private-canary-572938"
	a := account.Account{ID: "synthetic", Email: marker + "@example.org"}
	st := mc.Store{Keys: keys, Path: filepath.Join(config, "mailboxes.json"), Secrets: ring}
	must(t, st.Save(mc.Config{Accounts: []account.Account{a}}))
	c, err := OpenCurrent(dir, keys)
	must(t, err)
	defer c.Close()
	s := mail.Summary{UID: 1, Validity: 1, Subject: "subject"}
	raw := []byte("Subject: subject\r\n\r\n" + marker)
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	draft, err := c.SaveDraft(ctx, Draft{AccountID: a.ID, Body: marker, Attachments: []mail.Attachment{{Data: raw}}})
	must(t, err)
	_, err = c.QueueSent(ctx, a, a.DefaultSender(), raw)
	must(t, err)
	path, err := c.path(digest(raw))
	must(t, err)
	check := func(path string) {
		t.Helper()
		data, err := os.ReadFile(path)
		must(t, err)
		if len(data) == 0 || bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("SQLite format 3")) || bytes.Contains(data, []byte("CREATE TABLE")) || bytes.Contains(data, []byte(keys.DatabaseKey())) {
			t.Fatalf("unprotected or empty file %s", filepath.Base(path))
		}
	}
	check(st.Path)
	check(path)
	db := filepath.Join(dir, "mail.db")
	check(db + "-wal")
	must(t, c.Close())
	check(db)
	if bad, e := OpenCurrent(dir, vault.Ephemeral()); e == nil {
		bad.Close()
		t.Fatal("wrong database key accepted")
	}
	st.Keys, err = vault.Unlock(config, dir, ring)
	must(t, err)
	cfg, err := st.Load()
	must(t, err)
	if len(cfg.Accounts) != 1 || cfg.Accounts[0].Email != a.Email {
		t.Fatal("account lost")
	}
	c, err = OpenCurrent(dir, st.Keys)
	must(t, err)
	defer c.Close()
	got, err := c.Draft(ctx, draft.ID)
	must(t, err)
	if got.Body != marker || len(got.Attachments) != 1 || !bytes.Equal(got.Attachments[0].Data, raw) {
		t.Fatal("draft lost")
	}
	hits, err := c.Search(ctx, a, "INBOX", marker, 10)
	must(t, err)
	if hits.Total != 1 {
		t.Fatal("body search failed")
	}
	body, err := c.Body(ctx, a, "INBOX", s)
	must(t, err)
	if !bytes.Equal(raw, body) {
		t.Fatal("message lost")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	data[len(data)-1] ^= 1
	must(t, os.WriteFile(path, data, 0600))
	if _, err = c.Body(ctx, a, "INBOX", s); err == nil {
		t.Fatal("modified object accepted")
	}
}
