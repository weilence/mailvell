package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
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

func closedProfile(t *testing.T) profileSource {
	t.Helper()
	return func() (profile.Profile, error) {
		t.Fatal("command unexpectedly opened a profile")
		return profile.Profile{}, nil
	}
}

func checkUsage(t *testing.T, args ...string) {
	t.Helper()
	var out bytes.Buffer
	err := newRoot(args, &out, closedProfile(t)).ExecuteContext(t.Context())
	if !errors.Is(err, errUsage) || out.Len() != 0 {
		t.Errorf("%v: err=%v, stdout=%q", args, err, out.String())
	}
}

type queryFixture struct {
	root           profile.Profile
	store          mc.Store
	allowed, other account.Account
}

func newQueryFixture(t *testing.T) queryFixture {
	t.Helper()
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
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	now := time.Date(2026, 1, 5, 12, 30, 0, 0, time.UTC)
	for _, ac := range cfg.Accounts {
		must(db.SaveFolders(ctx, ac, []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Drafts", Role: mail.RoleDrafts, Selectable: true}}))
		for _, f := range []string{"INBOX", "Drafts"} {
			items := []mail.Summary{{UID: 2, Validity: 5, Subject: ac.ID + " " + f + " 合同", Date: now}, {UID: 1, Validity: 5, Subject: "旧合同", Date: now, Seen: true}}
			must(db.StorePage(ctx, ac, f, storage.Page{Items: items}, true))
			must(db.PutBody(ctx, ac, f, items[0], []byte("Content-Type: text/plain; charset=utf-8\r\n\r\n合成正文")))
		}
	}

	_, err = st.PutCLI(nil, true)
	must(err)
	grant := mc.GrantFor(a)
	_, err = st.PutCLI(&grant, true)
	must(err)
	return queryFixture{root, st, a, b}
}

func (f queryFixture) execute(t *testing.T, dest any, args ...string) error {
	t.Helper()
	var out bytes.Buffer
	cmd := newRoot(args, &out, func() (profile.Profile, error) { return f.root, nil })
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		if out.Len() != 0 {
			t.Fatal("leaked data on failure")
		}
		return err
	}
	if err := json.Unmarshal(out.Bytes(), dest); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return nil
}

func (f queryFixture) list(t *testing.T, args ...string) page {
	t.Helper()
	var p page
	if err := f.execute(t, &p, append(args, "--json")...); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return p
}

func (f queryFixture) wantError(t *testing.T, want error, args ...string) {
	t.Helper()
	var result json.RawMessage
	if err := f.execute(t, &result, append(args, "--json")...); !errors.Is(err, want) {
		t.Errorf("%v: got %v, want %v", args, err, want)
	}
}
