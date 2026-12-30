package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestIndependentIdentities(t *testing.T) {
	sec := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	account := acct.Account{Name: "163", Email: "me@example.org", Incoming: acct.Endpoint{Host: "imap.example.org", Port: "993", Username: "me@example.org", Security: "TLS"}}
	account.Outgoing = acct.Endpoint{Host: "smtp.example.org", Port: "465", Username: account.Email, Security: "TLS"}
	cfg, err := st.PutAccount(mailcore.Config{}, account, "imap-secret", "primary-secret")
	if err != nil {
		t.Fatal(err)
	}
	id := cfg.Accounts[0].ID
	for _, identity := range []acct.Identity{
		{AccountID: id, Email: "me@example.net", Outgoing: acct.Endpoint{Host: "relay.example.net", Port: "587", Username: "ldap-user", Security: "STARTTLS"}},
	} {
		cfg, err = st.AddIdentity(cfg, identity, "smtp-secret")
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Accounts) != 1 || len(loaded.Identities) != 1 || len(loaded.Senders(loaded.Accounts[0])) != 2 || loaded.Accounts[0].Outgoing.Host != "smtp.example.org" || loaded.Identities[0].Outgoing.Host != "relay.example.net" {
		t.Fatalf("wrong config %+v", loaded)
	}
	raw, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("secret")) || !json.Valid(raw) {
		t.Fatal("secrets leaked or invalid config")
	}
	if sec[acct.IdentitySecret(id)] != "primary-secret" || sec[acct.AccountSecret(id)] != "imap-secret" || sec[acct.IdentitySecret(loaded.Identities[0].ID)] != "smtp-secret" {
		t.Fatal("credential separation invalid")
	}
}

func TestMailboxRequiresBothProtocols(t *testing.T) {
	sec := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	a := acct.Account{Email: "me@example.org", Incoming: acct.Endpoint{Host: "imap.example.org", Port: "993", Username: "imap-user", Security: "TLS"}}
	if _, err := st.PutAccount(mailcore.Config{}, a, "in", "out"); err == nil || len(sec) > 0 {
		t.Fatal("missing SMTP accepted")
	}
	a.Outgoing = acct.Endpoint{Host: "smtp.example.org", Port: "587", Username: "smtp-user", Security: "STARTTLS"}
	if _, err := st.PutAccount(mailcore.Config{}, a, "in", ""); err == nil || len(sec) > 0 {
		t.Fatal("missing SMTP secret accepted")
	}
	cfg, err := st.PutAccount(mailcore.Config{}, a, "in", "out")
	if err != nil {
		t.Fatal(err)
	}
	a = cfg.Accounts[0]
	cfg, err = st.AddIdentity(cfg, acct.Identity{AccountID: a.ID, Email: "additional@example.org", Outgoing: a.Outgoing}, "extra")
	if err != nil {
		t.Fatal(err)
	}
	alias := cfg.Identities[0]
	changed := a
	changed.Outgoing.Host = "new.example.org"
	if _, err = st.PutAccount(cfg, changed, "", ""); err == nil {
		t.Fatal("redirected saved password")
	}
	next, err := st.PutAccount(cfg, changed, "", "new")
	if err != nil {
		t.Fatal(err)
	}
	got := next.Accounts[0]
	if got.ID != a.ID || sec[acct.AccountSecret(got.ID)] != "in" || sec[acct.IdentitySecret(got.SMTPCredential)] != "new" || sec[acct.IdentitySecret(alias.ID)] != "extra" || len(sec) != 3 || next.Identities[0] != alias {
		t.Fatal("credential or identity isolation failed")
	}
}

type failSMTP struct{ testutil.Secrets }

func (s failSMTP) Set(k, v string) error {
	if strings.HasPrefix(k, "smtp:") {
		return errors.New("keyring full")
	}
	return s.Secrets.Set(k, v)
}
func TestAddPreset(t *testing.T) {
	sec := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	ctx := t.Context()
	checks := 0
	verify := func(_ context.Context, p acct.Preset, secret string) error {
		checks++
		if secret != "synthetic" {
			return errors.New("rejected")
		}
		if p.Outgoing.Host != "smtp.163.com" {
			t.Fatal(p)
		}
		return nil
	}
	add := func() (mailcore.Config, error) {
		return st.AddPreset(ctx, mailcore.Config{}, "test@163.com", "Test", "synthetic", verify)
	}
	if _, err := st.AddPreset(ctx, mailcore.Config{}, "test@163.com", "", "wrong", verify); err == nil || len(sec) != 0 {
		t.Fatal("failed login persisted")
	}
	st.Secrets = failSMTP{sec}
	if _, err := add(); err == nil || len(sec) != 0 {
		t.Fatal("failed second key persisted")
	}
	if _, err := os.Stat(st.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected file", err)
	}
	st.Secrets = sec
	path := st.Path
	st.Path = filepath.Dir(path)
	if _, err := add(); err == nil || len(sec) != 0 {
		t.Fatal("failed save persisted")
	}
	st.Path = path
	cfg, err := add()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 0 {
		t.Fatal(cfg, err)
	}
	a, i := cfg.Accounts[0], cfg.Accounts[0].DefaultSender()
	if a.ID != i.AccountID || a.ID != i.ID || a.Incoming.Host != "imap.163.com" || i.Name != "Test" || sec[acct.AccountSecret(a.ID)] != "synthetic" || sec[acct.IdentitySecret(i.ID)] != "synthetic" {
		t.Fatal(cfg)
	}
	before := checks
	if _, err := st.AddPreset(ctx, cfg, "TEST@163.COM", "", "synthetic", verify); err == nil || checks != before {
		t.Fatal("duplicate login")
	}
	raw, err := st.Keys.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "synthetic") {
		t.Fatal("invalid credential storage", err)
	}
}

func TestCredentialRollback(t *testing.T) {
	sec := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "existing"), Secrets: sec}
	st.Path = filepath.Dir(st.Path)
	ep := acct.Endpoint{Host: "localhost", Port: "993", Username: "user", Security: "TLS"}
	cfg, err := st.PutAccount(mailcore.Config{}, acct.Account{Email: "me@example.org", Incoming: ep, Outgoing: ep}, "in", "password")
	if err == nil || len(cfg.Accounts) != 0 || len(sec) != 0 {
		t.Fatal("account rollback failed")
	}
	cfg.Accounts = []acct.Account{{ID: "one"}}
	cfg, err = st.AddIdentity(cfg, acct.Identity{AccountID: "one", Email: "me@example.net", Outgoing: ep}, "password")
	if err == nil || len(cfg.Identities) != 0 || len(sec) != 0 {
		t.Fatal("identity rollback failed")
	}
}

func TestRotate(t *testing.T) {
	sec := testutil.Secrets{}
	dir := t.TempDir()
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: sec}
	ep := acct.Endpoint{Host: "localhost", Port: "993", Username: "user", Security: "TLS"}
	cfg, err := st.PutAccount(mailcore.Config{}, acct.Account{Email: "me@example.org", Incoming: ep, Outgoing: ep}, "old", "smtp")
	if err != nil {
		t.Fatal(err)
	}
	ac := cfg.Accounts[0]
	st.Path = dir
	if _, err = st.PutAccount(cfg, ac, "new", ""); err == nil || sec[acct.AccountSecret(ac.ID)] != "old" || len(sec) != 2 {
		t.Fatal("old secret lost")
	}
	st.Path = filepath.Join(dir, "mailboxes.json")
	next, err := st.PutAccount(cfg, ac, "new", "")
	if err != nil || next.Accounts[0].ID != ac.ID || len(sec) != 2 || sec[acct.AccountSecret(next.Accounts[0].IMAPCredential)] != "new" {
		t.Fatal("rotation failed", err)
	}
}

func TestPlainPresetEnvironment(t *testing.T) {
	dir := t.TempDir()
	st := mailcore.Store{Keys: vault.Plain(), Secrets: vault.NewFileSecrets(dir), Path: filepath.Join(dir, "mailboxes.json")}
	const name = "MAILVELL_SECRET_WORK_PASSWORD"
	t.Setenv(name, "synthetic-value")
	verified := false
	add := func() (mailcore.Config, error) {
		return st.AddPreset(t.Context(), mailcore.Config{}, "sample@163.com", "", "env:"+name, func(_ context.Context, _ acct.Preset, secret string) error {
			verified = true
			if secret != "synthetic-value" {
				t.Fatal("wrong verification input")
			}
			return nil
		})
	}
	cfg, err := add()
	if err != nil || !verified {
		t.Fatal("verification", err)
	}
	for _, file := range []string{st.Path, filepath.Join(dir, vault.CredentialsFile)} {
		raw, e := os.ReadFile(file)
		if e != nil || bytes.Contains(raw, []byte("synthetic-value")) {
			t.Fatal("plaintext value leaked", e)
		}
	}
	ac := cfg.Accounts[0]
	t.Setenv(name, "changed")
	for _, key := range []string{ac.SecretKey(), ac.DefaultSender().SecretKey()} {
		if v, e := vault.NewFileSecrets(dir).Get(key); e != nil || v != "changed" {
			t.Fatal("reference lost", e)
		}
	}
	t.Setenv(name, "")
	verified = false
	if _, err = add(); err == nil || verified {
		t.Fatal("missing environment must stop before verification")
	}
}
