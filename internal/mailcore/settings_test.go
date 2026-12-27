package mailcore

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type countingSecrets struct {
	memorySecrets
	writes, deletes int
}

func (s *countingSecrets) Get(id string) (string, error) { return s.memorySecrets.Get(id) }
func (s *countingSecrets) Set(id, v string) error {
	s.writes++
	return s.memorySecrets.Set(id, v)
}
func (s *countingSecrets) Delete(id string) error {
	s.deletes++
	return s.memorySecrets.Delete(id)
}

func testAccount() Account {
	return Account{
		Name:     "工作邮箱",
		Email:    "me@example.org",
		Incoming: Endpoint{Host: "imap.example.org", Port: "993", Username: "me@example.org", Security: "TLS"},
		Outgoing: Endpoint{Host: "smtp.example.org", Port: "465", Username: "me@example.org", Security: "TLS"},
	}
}

func TestAccountCacheSettingsOptionsAndValidation(t *testing.T) {
	if DefaultOfflineDays != 90 || DefaultCacheLimit != 5<<30 {
		t.Fatalf("defaults changed: offline=%d limit=%d", DefaultOfflineDays, DefaultCacheLimit)
	}
	days := OfflineOptions()
	if !slices.Equal(days, []int{0, 7, 30, 90, 180, 365}) {
		t.Fatalf("offline options: %v", days)
	}
	limits := CacheLimitOptions()
	for _, want := range []int64{512 << 20, 1 << 30, 2 << 30, 5 << 30, 10 << 30} {
		if !slices.Contains(limits, want) {
			t.Fatalf("cache limit option %d missing from %v", want, limits)
		}
	}
	days[0] = 123
	limits[0] = 1
	if OfflineOptions()[0] != 0 || CacheLimitOptions()[0] == 1 {
		t.Fatal("option lists expose internal storage")
	}
	for _, valid := range []int{0, 7, 30, 90, 180, 365} {
		if !ValidOfflineDays(valid) {
			t.Fatalf("offline days %d rejected", valid)
		}
	}
	for _, invalid := range []int{-1, 1, 5, 45, 500} {
		if ValidOfflineDays(invalid) {
			t.Fatalf("offline days %d accepted", invalid)
		}
	}
	for _, valid := range CacheLimitOptions() {
		if !ValidCacheLimit(valid) {
			t.Fatalf("cache limit %d rejected", valid)
		}
	}
	for _, invalid := range []int64{-1, 0, 1, 100 << 20} {
		if ValidCacheLimit(invalid) {
			t.Fatalf("cache limit %d accepted", invalid)
		}
	}
}

func TestAccountCacheSettingsJSONRoundTrip(t *testing.T) {
	off := 0
	explicit := Account{ID: "x", OfflineDays: &off}
	data, err := json.Marshal(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"OfflineDays":0`)) {
		t.Fatalf("explicit off not serialized: %s", data)
	}
	var back Account
	if err = json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.OfflineDays == nil || *back.OfflineDays != 0 || back.OfflineWindow() != 0 {
		t.Fatalf("explicit off did not round trip: %+v %s", back, data)
	}

	// Missing fields keep the legacy defaults.
	var missing Account
	if err = json.Unmarshal([]byte(`{"ID":"y"}`), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.OfflineDays != nil || missing.OfflineWindow() != DefaultOfflineDays || missing.CacheLimit != 0 || missing.CacheLimitBytes() != DefaultCacheLimit {
		t.Fatalf("missing cache settings did not use defaults: %+v", missing)
	}
	// Unsupported values in a hand-edited configuration also read as defaults.
	badDays := 45
	bad := Account{ID: "bad", OfflineDays: &badDays, CacheLimit: 123}
	if bad.OfflineWindow() != DefaultOfflineDays || bad.CacheLimitBytes() != DefaultCacheLimit {
		t.Fatalf("invalid cache settings did not use defaults: %+v", bad)
	}
	// Defaults are omitted when saving, so unchanged accounts keep the old
	// configuration shape.
	plain, err := json.Marshal(Account{ID: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain, []byte("OfflineDays")) || bytes.Contains(plain, []byte("CacheLimit")) {
		t.Fatalf("default cache settings serialized: %s", plain)
	}
	days := 365
	limit := int64(10 << 30)
	set := Account{ID: "z", OfflineDays: &days, CacheLimit: limit}
	data, err = json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"OfflineDays":365`)) || !bytes.Contains(data, []byte(`"CacheLimit":10737418240`)) {
		t.Fatalf("cache settings not serialized: %s", data)
	}
	var back2 Account
	if err = json.Unmarshal(data, &back2); err != nil {
		t.Fatal(err)
	}
	if back2.OfflineDays == nil || *back2.OfflineDays != 365 || back2.OfflineWindow() != 365 || back2.CacheLimitBytes() != limit {
		t.Fatalf("cache settings did not round trip: %+v", back2)
	}
}

func TestLegacyAccountConfigUsesCacheDefaults(t *testing.T) {
	type legacyAccount struct {
		ID, Name, Email                string
		Incoming, Outgoing             Endpoint
		IMAPCredential, SMTPCredential string
		SentFolder                     string
		ServerSaves                    bool
	}
	legacy := struct {
		Accounts   []legacyAccount
		Identities []Identity
	}{Accounts: []legacyAccount{{
		ID: "old", Name: "旧邮箱", Email: "old@example.org",
		Incoming: Endpoint{Host: "imap.example.org", Port: "993", Username: "old@example.org", Security: "TLS"},
		Outgoing: Endpoint{Host: "smtp.example.org", Port: "465", Username: "old@example.org", Security: "TLS"},
	}}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("OfflineDays")) || bytes.Contains(data, []byte("CacheLimit")) {
		t.Fatalf("legacy fixture has cache fields: %s", data)
	}
	path := filepath.Join(t.TempDir(), "mailboxes.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	sec := &countingSecrets{memorySecrets: memorySecrets{}}
	st := Store{Path: path, Secrets: sec}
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
	sec := &countingSecrets{memorySecrets: memorySecrets{}}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	cfg, err := st.PutAccount(Config{}, testAccount(), "imap-code", "smtp-code")
	if err != nil {
		t.Fatal(err)
	}
	stored := cfg.Accounts[0]
	imapCredential, smtpCredential := stored.IMAPCredential, stored.SMTPCredential
	imapKey, smtpKey := AccountSecret(stored.ID), IdentitySecret(stored.ID)
	if sec.writes != 2 || sec.memorySecrets[imapKey] != "imap-code" || sec.memorySecrets[smtpKey] != "smtp-code" {
		t.Fatalf("setup credentials: %+v writes=%d secrets=%v", stored, sec.writes, sec.memorySecrets)
	}
	writes, deletes := sec.writes, sec.deletes

	for _, days := range []int{0, 7, 30, 90, 180, 365} {
		value := days
		updated := stored
		updated.OfflineDays = &value
		for _, limit := range CacheLimitOptions() {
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
	if sec.memorySecrets[imapKey] != "imap-code" || sec.memorySecrets[smtpKey] != "smtp-code" {
		t.Fatalf("stored credentials changed: %v", sec.memorySecrets)
	}
	// Explicitly disabling automatic offline loading is persisted as 0, not
	// as the absence of the field.
	off := 0
	cfg.Accounts[0].OfflineDays = &off
	cfg, err = st.PutAccount(cfg, cfg.Accounts[0], "", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(st.Path)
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
	sec := &countingSecrets{memorySecrets: memorySecrets{}}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	cfg, err := st.PutAccount(Config{}, testAccount(), "imap-code", "smtp-code")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(st.Path)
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
	after, err := os.ReadFile(st.Path)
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
