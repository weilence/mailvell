package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestDiscoveryDoesNotOpenProfile(t *testing.T) {
	t.Chdir(t.TempDir())
	root := func() (profile.Profile, error) { t.Fatal("accessed profile"); return profile.Profile{}, nil }
	for _, args := range [][]string{{"--help"}, {"version"}, {"skills"}, {"skills", "get", "search"}, {"skills", "get", "read"}, {"install-skills", "--project"}, {"install-skills", "--project"}} {
		var b bytes.Buffer
		if err := execute(t.Context(), args, &b, root); err != nil || b.Len() == 0 {
			t.Fatal(args, err)
		}
	}
	path := filepath.Join(".agents", "skills", "mailvell", "SKILL.md")
	if err := os.WriteFile(path, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := install(".", "codex"); err == nil {
		t.Fatal("overwrote skill")
	}
	if b, _ := os.ReadFile(path); string(b) != "custom" {
		t.Fatal("lost user file")
	}
	for _, args := range [][]string{{"mail", "send"}, {"mail", "search", "x", "--remote"}, {"mail", "search"}, {"mail", "list", "--limit", "101"}, {"mail", "list", "--after", "bad"}} {
		if err := execute(t.Context(), args, &bytes.Buffer{}, root); !errors.Is(err, errUsage) {
			t.Fatal(args, err)
		}
	}
}

func TestQueryAuthorizedIndex(t *testing.T) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := profile.Profile{Config: filepath.Join(t.TempDir(), vault.Directory), Cache: filepath.Join(t.TempDir(), vault.Directory), Ring: testutil.Secrets{}}
	keys, err := root.Keys()
	must(err)
	st := root.Store(keys)
	a := account.Account{ID: "one", Email: "one@example.org"}
	b := account.Account{ID: "two", Email: "two@example.org"}
	cfg := mc.Config{Accounts: []account.Account{a, b}}
	must(st.Save(cfg))
	db, err := storage.Open(root.Cache, keys)
	must(err)
	defer db.Close()
	now := time.Date(2026, 1, 5, 12, 30, 0, 0, time.UTC)
	for _, ac := range cfg.Accounts {
		must(db.SaveFolders(ctx, ac, []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Drafts", Role: mail.RoleDrafts, Selectable: true}}))
		for _, f := range []string{"INBOX", "Drafts"} {
			items := []mail.Summary{{UID: 2, Validity: 5, Subject: ac.ID + " " + f + " 合同", Date: now}, {UID: 1, Validity: 5, Subject: "旧合同", Date: now, Seen: true}}
			must(db.StorePage(ctx, ac, f, storage.Page{Items: items}, true))
			must(db.PutBody(ctx, ac, f, items[0], []byte("Content-Type: text/plain; charset=utf-8\r\n\r\n合成正文")))
		}
	}
	run := func(args ...string) (page, error) {
		t.Helper()
		var out bytes.Buffer
		err := execute(ctx, append(args, "--json"), &out, func() (profile.Profile, error) { return root, nil })
		var p page
		if err == nil {
			must(json.Unmarshal(out.Bytes(), &p))
		} else if out.Len() > 0 {
			t.Fatal("leaked data on failure")
		}
		return p, err
	}
	if _, err = run("account", "list"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	_, err = st.PutCLI(nil, true)
	must(err)
	grant := mc.GrantFor(a)
	_, err = st.PutCLI(&grant, true)
	must(err)
	for _, cmd := range []string{"account", "folder", "mail"} {
		p, e := run(cmd, "list", "--account", "two")
		if !errors.Is(e, errDenied) || len(p.Items) > 0 {
			t.Fatal("unauthorized", cmd, e)
		}
	}
	p, err := run("mail", "search", "合同", "--limit", "1")
	must(err)
	if len(p.Items) != 1 || p.Next == nil || p.Items[0].Account != "one" || !strings.Contains(p.Items[0].Subject, "INBOX") {
		t.Fatal(p)
	}
	more, err := run("mail", "search", "合同", "--limit", "1", "--cursor", *p.Next)
	must(err)
	if len(more.Items) != 1 || more.Next != nil || more.Items[0].ID == p.Items[0].ID {
		t.Fatal(more)
	}
	if _, err = run("mail", "search", "other", "--limit", "1", "--cursor", *p.Next); !errors.Is(err, errCursor) {
		t.Fatal(err)
	}
	unread, err := run("mail", "list", "--unread", "--after", "2026-01-04")
	must(err)
	if len(unread.Items) != 1 || unread.Items[0].ID != p.Items[0].ID {
		t.Fatal(unread)
	}
	filtered, err := run("mail", "search", "--subject", "旧合同")
	must(err)
	if len(filtered.Items) != 1 || filtered.Items[0].ID != more.Items[0].ID {
		t.Fatal(filtered)
	}
	if _, err = run("mail", "read", more.Items[0].ID); !errors.Is(err, errUncached) {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(execute(ctx, []string{"mail", "read", p.Items[0].ID, "--max-chars", "2", "--json"}, &out, func() (profile.Profile, error) { return root, nil }))
	var body record
	must(json.Unmarshal(out.Bytes(), &body))
	if body.Body == nil || *body.Body != "合成" || body.NextOffset == nil || *body.NextOffset != 2 {
		t.Fatal(out.String())
	}
	for _, target := range []storage.Hit{
		{Position: storage.Position{Scope: storage.Scope(b), Folder: "INBOX", UID: 2, Validity: 5}},
		{Position: storage.Position{Scope: storage.Scope(a), Folder: "Drafts", UID: 2, Validity: 5}},
		{Position: storage.Position{Scope: storage.Scope(a), Folder: "INBOX", UID: 2, Validity: 4}},
	} {
		if _, err = run("mail", "read", messageID(target)); !errors.Is(err, errMissing) {
			t.Fatal("forged id", err)
		}
	}
	_, err = st.PutCLI(&grant, false)
	must(err)
	if _, err = run("mail", "search", "合同", "--limit", "1", "--cursor", *p.Next); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
}
