package integration_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/cli"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/vault"
	"github.com/zalando/go-keyring"
)

func TestCLISharesActiveDatabase(t *testing.T) {
	dir := os.Getenv("MAILVELL_QUERY_FIXTURE")
	if dir == "" {
		dir = t.TempDir()
		t.Setenv("HOME", dir)
		for _, name := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA"} {
			t.Setenv(name, filepath.Join(dir, name))
		}
	}
	root, err := profile.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root.Config, root.Cache} {
		rel, e := filepath.Rel(dir, path)
		if e != nil || !filepath.IsLocal(rel) {
			t.Fatal("fixture not isolated")
		}
	}
	if os.Getenv("MAILVELL_QUERY_FIXTURE") != "" {
		keyring.MockInit()
		os.Exit(cli.Run(t.Context(), []string{"mail", "list", "--json"}, os.Stdout, os.Stderr))
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	plain := root.Other()
	must(plain.SelectMode())
	st := plain.Store(vault.Plain())
	ac := account.Account{ID: "local", Email: "fixture@example.org"}
	must(st.Save(mc.Config{Accounts: []account.Account{ac}, CLIEnabled: true, CLIQuery: []mc.CLIGrant{mc.GrantFor(ac)}}))
	db, err := storage.Open(plain.Cache, st.Keys)
	must(err)
	must(db.Close())
	session, err := root.OpenExisting()
	must(err)
	defer session.Close()
	db, err = storage.OpenExisting(plain.Cache, st.Keys, false)
	must(err)
	defer db.Close()
	must(db.StorePage(t.Context(), ac, "INBOX", storage.Page{Items: []mail.Summary{{Validity: 1, UID: 1, Subject: "fixtureCLI"}}}, true))
	run := func(ok bool, want string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCLISharesActiveDatabase$")
		cmd.Env = append(os.Environ(), "MAILVELL_QUERY_FIXTURE="+dir)
		out, e := cmd.CombinedOutput()
		if (e == nil) != ok || !bytes.Contains(out, []byte(want)) || (!ok && bytes.Contains(out, []byte("fixtureCLI"))) {
			t.Fatalf("%v: %s", e, out)
		}
	}
	run(true, "fixtureCLI")
	_, err = st.PutCLI(nil, false)
	must(err)
	run(false, "permission_denied")
	must(plain.Request(st.Keys))
	run(false, "migration_pending")
}
