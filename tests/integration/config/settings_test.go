package config_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

type countingSecrets struct {
	testutil.Secrets
	writes, deletes int
}

func (s *countingSecrets) Get(id string) (string, error) { return s.Secrets.Get(id) }
func (s *countingSecrets) Set(id, v string) error {
	s.writes++
	return s.Secrets.Set(id, v)
}
func (s *countingSecrets) Delete(id string) error {
	s.deletes++
	return s.Secrets.Delete(id)
}

func testAccount() account.Account {
	return account.Account{
		Name:     "工作邮箱",
		Email:    "me@example.org",
		Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "me@example.org", Security: "TLS"},
		Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "me@example.org", Security: "TLS"},
	}
}

func TestLegacyAccountConfigUsesCacheDefaults(t *testing.T) {
	type legacyAccount struct {
		ID, Name, Email                string
		Incoming, Outgoing             account.Endpoint
		IMAPCredential, SMTPCredential string
		SentFolder                     string
		ServerSaves                    bool
	}
	legacy := struct {
		Accounts   []legacyAccount
		Identities []account.Identity
	}{Accounts: []legacyAccount{{
		ID: "old", Name: "旧邮箱", Email: "old@example.org",
		Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "old@example.org", Security: "TLS"},
		Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "old@example.org", Security: "TLS"},
	}}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("OfflineDays")) || bytes.Contains(data, []byte("CacheLimit")) {
		t.Fatalf("legacy fixture has cache fields: %s", data)
	}
	path := filepath.Join(t.TempDir(), "mailboxes.json")
	if err = os.WriteFile(path, testutil.Keys.Seal(filepath.Base(path), data), 0600); err != nil {
		t.Fatal(err)
	}
	sec := &countingSecrets{Secrets: testutil.Secrets{}}
	st := mailcore.Store{Keys: testutil.Keys, Path: path, Secrets: sec}
	cfg, err := st.Load()
	if err != nil || len(cfg.Accounts) != 1 {
		t.Fatalf("load legacy config: %v %+v", err, cfg)
	}
	old := cfg.Accounts[0]
	if old.OfflineDays != nil || old.OfflineWindow() != 90 || old.CacheLimit != 0 || old.CacheLimitBytes() != 5<<30 {
		t.Fatalf("legacy defaults wrong: %+v", old)
	}
	// Saving new cache settings without new secrets preserves the account and
	// writes no credentials.
	days := 30
	changed := old
	changed.OfflineDays = &days
	changed.CacheLimit = 1 << 30
	next, err := st.PutAccount(cfg, changed, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if sec.writes != 0 || sec.deletes != 0 {
		t.Fatalf("cache settings touched credentials: writes=%d deletes=%d", sec.writes, sec.deletes)
	}
	if next.Accounts[0].Incoming != old.Incoming || next.Accounts[0].Outgoing != old.Outgoing || next.Accounts[0].Email != old.Email {
		t.Fatalf("cache settings changed server configuration: %+v", next.Accounts[0])
	}
	reloaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Accounts[0].OfflineWindow() != 30 || reloaded.Accounts[0].CacheLimitBytes() != 1<<30 {
		t.Fatalf("cache settings not persisted: %+v", reloaded.Accounts[0])
	}
}

func TestPutAccountCacheSettingsPreserveCredentials(t *testing.T) {
	sec := &countingSecrets{Secrets: testutil.Secrets{}}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	cfg, err := st.PutAccount(mailcore.Config{}, testAccount(), "imap-code", "smtp-code")
	if err != nil {
		t.Fatal(err)
	}
	stored := cfg.Accounts[0]
	imapCredential, smtpCredential := stored.IMAPCredential, stored.SMTPCredential
	imapKey, smtpKey := account.AccountSecret(stored.ID), account.IdentitySecret(stored.ID)
	if sec.writes != 2 || sec.Secrets[imapKey] != "imap-code" || sec.Secrets[smtpKey] != "smtp-code" {
		t.Fatalf("setup credentials: %+v writes=%d secrets=%v", stored, sec.writes, sec.Secrets)
	}
	writes, deletes := sec.writes, sec.deletes

	for _, days := range []int{0, 7, 30, 90, 180, 365} {
		value := days
		updated := stored
		updated.OfflineDays = &value
		for _, limit := range account.CacheLimitOptions() {
			updated.CacheLimit = limit
			cfg, err = st.PutAccount(cfg, updated, "", "")
			if err != nil {
				t.Fatalf("valid cache settings %d/%d rejected: %v", days, limit, err)
			}
		}
	}
	if sec.writes != writes || sec.deletes != deletes {
		t.Fatalf("cache settings wrote credentials: writes=%d deletes=%d", sec.writes-writes, sec.deletes-deletes)
	}
	got := cfg.Accounts[0]
	if got.IMAPCredential != imapCredential || got.SMTPCredential != smtpCredential || got.Incoming != stored.Incoming || got.Outgoing != stored.Outgoing || got.Email != stored.Email {
		t.Fatalf("cache settings changed credentials or server: %+v", got)
	}
	if sec.Secrets[imapKey] != "imap-code" || sec.Secrets[smtpKey] != "smtp-code" {
		t.Fatalf("stored credentials changed: %v", sec.Secrets)
	}
	// Explicitly disabling automatic offline loading is persisted as 0, not
	// as the absence of the field.
	off := 0
	cfg.Accounts[0].OfflineDays = &off
	cfg, err = st.PutAccount(cfg, cfg.Accounts[0], "", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"OfflineDays": 0`)) {
		t.Fatalf("explicit off not in config: %s", raw)
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Accounts[0].OfflineDays == nil || loaded.Accounts[0].OfflineWindow() != 0 {
		t.Fatalf("explicit off lost: %+v", loaded.Accounts[0])
	}
	if loaded.Accounts[0].IMAPCredential != imapCredential || loaded.Accounts[0].SMTPCredential != smtpCredential {
		t.Fatalf("credential references changed: %+v", loaded.Accounts[0])
	}
}

func TestPutAccountRejectsInvalidCacheSettings(t *testing.T) {
	sec := &countingSecrets{Secrets: testutil.Secrets{}}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	cfg, err := st.PutAccount(mailcore.Config{}, testAccount(), "imap-code", "smtp-code")
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	writes, deletes := sec.writes, sec.deletes
	for _, days := range []int{-1, 1, 5, 45, 500} {
		value := days
		bad := cfg.Accounts[0]
		bad.OfflineDays = &value
		if _, err = st.PutAccount(cfg, bad, "", ""); err == nil {
			t.Fatalf("offline days %d accepted", days)
		}
	}
	for _, limit := range []int64{-1, 1, 100 << 20, 3 << 30} {
		bad := cfg.Accounts[0]
		bad.CacheLimit = limit
		if _, err = st.PutAccount(cfg, bad, "", ""); err == nil {
			t.Fatalf("cache limit %d accepted", limit)
		}
	}
	after, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("invalid cache settings changed the config file")
	}
	if sec.writes != writes || sec.deletes != deletes {
		t.Fatalf("invalid cache settings touched credentials: writes=%d deletes=%d", sec.writes-writes, sec.deletes-deletes)
	}
}
