package mailcore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSyncSettingsDefaultsAndEffectiveSanitization(t *testing.T) {
	defaults := DefaultSyncSettings()
	if defaults.InboxIdleSafetySeconds != 15*60 || defaults.InboxPollSeconds != 3*60 ||
		defaults.SelectedFolderSeconds != 3*60 || defaults.OtherFolderSeconds != 15*60 ||
		defaults.FolderListSeconds != 15*60 || defaults.IdleWaitSeconds != 20*60 ||
		defaults.BackoffBaseSeconds != 5 || defaults.BackoffMaxSeconds != 5*60 ||
		defaults.JobTimeoutSeconds != 3*60 || defaults.DraftDebounceMilliseconds != 800 {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}
	var old Config
	if err := json.Unmarshal([]byte(`{"Accounts":[{"ID":"a","Email":"a@example.org"}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Sync != nil {
		t.Fatal("old config unexpectedly had Sync")
	}
	if got := old.EffectiveSync(); got != defaults {
		t.Fatalf("missing Sync fields did not use defaults: %+v", got)
	}
	partial := Config{Sync: &SyncSettings{InboxIdleSafetySeconds: 600}}
	got := partial.EffectiveSync()
	if got.InboxIdleSafetySeconds != 600 || got.SelectedFolderSeconds != defaults.SelectedFolderSeconds ||
		got.DraftDebounceMilliseconds != defaults.DraftDebounceMilliseconds {
		t.Fatalf("partial Sync fields did not merge defaults: %+v", got)
	}
	// Zero, negative, out-of-range and reversed pairs sanitize to safe values.
	bad := SyncSettings{
		InboxIdleSafetySeconds: 0, InboxPollSeconds: -1, SelectedFolderSeconds: 999999,
		OtherFolderSeconds: 0, FolderListSeconds: -5, IdleWaitSeconds: 5000,
		BackoffBaseSeconds: 600, BackoffMaxSeconds: 10, JobTimeoutSeconds: 0,
		DraftDebounceMilliseconds: 100000,
	}
	if cleaned := bad.Effective(); cleaned != defaults {
		t.Fatalf("invalid settings were not sanitized: %+v", cleaned)
	}
	overrides := SyncSettings{
		SelectedFolderSeconds: 45, InboxIdleSafetySeconds: 999999, BackoffBaseSeconds: 600,
	}
	kept := overrides.Overrides()
	if kept.SelectedFolderSeconds != 45 || kept.InboxIdleSafetySeconds != 0 ||
		kept.BackoffBaseSeconds != 0 || kept.DraftDebounceMilliseconds != 0 {
		t.Fatalf("invalid or unset overrides were not cleared: %+v", kept)
	}
	if kept := defaults.Overrides(); kept != (SyncSettings{}) {
		t.Fatalf("default-valued fields were kept as overrides: %+v", kept)
	}
}

func TestSyncSettingsValidationRanges(t *testing.T) {
	defaults := DefaultSyncSettings()
	if err := defaults.Validate(); err != nil {
		t.Fatal(err)
	}
	check := func(name string, mutate func(*SyncSettings)) {
		t.Helper()
		s := defaults
		mutate(&s)
		if err := s.Validate(); err == nil {
			t.Fatalf("%s accepted %+v", name, s)
		}
	}
	check("negative idle safety", func(s *SyncSettings) { s.InboxIdleSafetySeconds = -1 })
	check("negative poll", func(s *SyncSettings) { s.InboxPollSeconds = -1 })
	check("too small selected", func(s *SyncSettings) { s.SelectedFolderSeconds = 4 })
	check("too large other", func(s *SyncSettings) { s.OtherFolderSeconds = 86401 })
	check("too large folder list", func(s *SyncSettings) { s.FolderListSeconds = 86401 })
	check("idle wait over 28 minutes", func(s *SyncSettings) { s.IdleWaitSeconds = 1681 })
	check("idle wait below minimum", func(s *SyncSettings) { s.IdleWaitSeconds = 29 })
	check("negative backoff", func(s *SyncSettings) { s.BackoffBaseSeconds = -1 })
	check("reversed backoff", func(s *SyncSettings) {
		s.BackoffBaseSeconds = 600
		s.BackoffMaxSeconds = 300
	})
	check("negative backoff max", func(s *SyncSettings) { s.BackoffMaxSeconds = -1 })
	check("job timeout negative", func(s *SyncSettings) { s.JobTimeoutSeconds = -1 })
	check("draft debounce too small", func(s *SyncSettings) { s.DraftDebounceMilliseconds = 99 })
	check("draft debounce too large", func(s *SyncSettings) { s.DraftDebounceMilliseconds = 60001 })
	valid := SyncSettings{
		InboxIdleSafetySeconds: 30, InboxPollSeconds: 5, SelectedFolderSeconds: 5,
		OtherFolderSeconds: 10, FolderListSeconds: 10, IdleWaitSeconds: 1680,
		BackoffBaseSeconds: 1, BackoffMaxSeconds: 86400, JobTimeoutSeconds: 5,
		DraftDebounceMilliseconds: 100,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("minimum boundaries rejected: %v", err)
	}
	if err := (SyncSettings{InboxIdleSafetySeconds: 30, InboxPollSeconds: 5, SelectedFolderSeconds: 5,
		OtherFolderSeconds: 10, FolderListSeconds: 10, IdleWaitSeconds: 1680,
		BackoffBaseSeconds: 3600, BackoffMaxSeconds: 3600, JobTimeoutSeconds: 1800,
		DraftDebounceMilliseconds: 60000}).Validate(); err != nil {
		t.Fatalf("equal backoff boundaries rejected: %v", err)
	}
	// Zero/omitted fields mean unset and inherit defaults.
	if err := (SyncSettings{}).Validate(); err != nil {
		t.Fatalf("all-default settings rejected: %v", err)
	}
	partial := SyncSettings{SelectedFolderSeconds: 45, DraftDebounceMilliseconds: 250}
	if err := partial.Validate(); err != nil {
		t.Fatalf("partial settings rejected: %v", err)
	}
	effective := partial.Effective()
	if effective.SelectedFolderSeconds != 45 || effective.DraftDebounceMilliseconds != 250 ||
		effective.InboxIdleSafetySeconds != DefaultInboxIdleSafetySeconds ||
		effective.OtherFolderSeconds != DefaultOtherFolderSeconds {
		t.Fatalf("partial settings did not use defaults for omitted fields: %+v", effective)
	}
	if err := (SyncSettings{BackoffBaseSeconds: 600}).Validate(); err == nil {
		t.Fatal("base above the default max was accepted")
	}
	if err := (SyncSettings{BackoffMaxSeconds: 2}).Validate(); err == nil {
		t.Fatal("max below the default base was accepted")
	}
	if err := (SyncSettings{BackoffMaxSeconds: 600}).Validate(); err != nil {
		t.Fatalf("max above the default base was rejected: %v", err)
	}
	if err := (SyncSettings{BackoffBaseSeconds: 600, BackoffMaxSeconds: 600}).Validate(); err != nil {
		t.Fatalf("equal explicit backoff was rejected: %v", err)
	}
}

func TestStorePutSyncSettingsPreservesAccountsAndCredentials(t *testing.T) {
	secrets := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
	ac := Account{ID: "a", Name: "主邮箱", Email: "user@example.org", Incoming: Endpoint{"imap.example.org", "993", "user", "TLS"}, Outgoing: Endpoint{"smtp.example.org", "465", "user", "TLS"}}
	id := Identity{ID: "alias", AccountID: "a", Email: "alias@example.org", Outgoing: Endpoint{"smtp.example.org", "465", "alias", "TLS"}}
	cfg := Config{Accounts: []Account{ac}, Identities: []Identity{id}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	next, err := st.PutAccount(cfg, ac, "imap-secret", "smtp-secret")
	if err != nil {
		t.Fatal(err)
	}
	beforeSecrets := len(secrets)
	custom := SyncSettings{SelectedFolderSeconds: 45, DraftDebounceMilliseconds: 250}
	updated, err := st.PutSyncSettings(next, custom)
	if err != nil {
		t.Fatal(err)
	}
	if len(secrets) != beforeSecrets || len(updated.Accounts) != 1 || len(updated.Identities) != 1 ||
		updated.Accounts[0].IMAPCredential != next.Accounts[0].IMAPCredential ||
		updated.Accounts[0].SMTPCredential != next.Accounts[0].SMTPCredential {
		t.Fatalf("sync settings save changed accounts/credentials: %+v secrets=%d", updated, len(secrets))
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sync == nil || loaded.Sync.SelectedFolderSeconds != 45 || loaded.Sync.DraftDebounceMilliseconds != 250 ||
		loaded.Sync.InboxIdleSafetySeconds != 0 || loaded.Sync.OtherFolderSeconds != 0 {
		t.Fatalf("sync settings not persisted: %+v", loaded.Sync)
	}
	if got := loaded.EffectiveSync(); got.InboxIdleSafetySeconds != DefaultInboxIdleSafetySeconds ||
		got.SelectedFolderSeconds != 45 || got.DraftDebounceMilliseconds != 250 {
		t.Fatalf("unset fields did not use defaults: %+v", got)
	}
	raw, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	var storedSync map[string]int
	if err := json.Unmarshal(stored["Sync"], &storedSync); err != nil {
		t.Fatal(err)
	}
	if len(storedSync) != 2 || storedSync["SelectedFolderSeconds"] != 45 ||
		storedSync["DraftDebounceMilliseconds"] != 250 {
		t.Fatalf("unset defaults were written to mailboxes.json: %v", storedSync)
	}
	// Invalid input is rejected without changing the file.
	invalid := custom
	invalid.BackoffBaseSeconds = 900
	invalid.BackoffMaxSeconds = 300
	if _, err := st.PutSyncSettings(loaded, invalid); err == nil {
		t.Fatal("invalid settings were accepted")
	}
	after, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if after.Sync == nil || *after.Sync != custom {
		t.Fatalf("failed save changed config: %+v", after.Sync)
	}
	// An account/cache save holding an older config snapshot must not erase
	// the newly persisted global sync settings.
	if _, err := st.PutAccount(cfg, ac, "", ""); err != nil {
		t.Fatal(err)
	}
	merged, err := st.Load()
	if err != nil || merged.Sync == nil || *merged.Sync != custom {
		t.Fatalf("account save erased sync settings: %+v %v", merged.Sync, err)
	}
	cleared, err := st.PutSyncSettings(merged, SyncSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Sync != nil {
		t.Fatalf("clearing explicit settings did not restore defaults: %+v", cleared.Sync)
	}
	if got := cleared.EffectiveSync(); got != DefaultSyncSettings() {
		t.Fatalf("cleared settings did not use defaults: %+v", got)
	}
	if afterClear, err := st.Load(); err != nil || afterClear.Sync != nil {
		t.Fatalf("cleared Sync section still persisted: %+v %v", afterClear.Sync, err)
	}
	if next, err := st.PutSyncSettings(cleared, DefaultSyncSettings()); err != nil || next.Sync != nil {
		t.Fatalf("default-valued overrides were persisted: %+v %v", next.Sync, err)
	}
	// A hand-edited or legacy file with missing Sync section still loads safely.
	if err := os.WriteFile(st.Path, []byte(`{"Accounts":[{"ID":"a"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := legacy.EffectiveSync(); got != DefaultSyncSettings() {
		t.Fatalf("legacy config defaults: %+v", got)
	}
	if err := os.WriteFile(st.Path, []byte(`{"Sync":{"SelectedFolderSeconds":-2,"BackoffBaseSeconds":700,"BackoffMaxSeconds":600}}`), 0600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := corrupt.EffectiveSync(); got != DefaultSyncSettings() {
		t.Fatalf("invalid hand-edited fields were not sanitized: %+v", got)
	}
}

func TestSyncSettingsFieldNamesInErrors(t *testing.T) {
	s := DefaultSyncSettings()
	s.InboxIdleSafetySeconds = -1
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "收件箱 IDLE 安全核对") {
		t.Fatalf("range error lacks field name: %v", err)
	}
	s = DefaultSyncSettings()
	s.BackoffBaseSeconds, s.BackoffMaxSeconds = 600, 300
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "失败退避上限") {
		t.Fatalf("reversed backoff error lacks cause: %v", err)
	}
}

func TestConcurrentAccountAndSyncSettingsSavesPreserveBoth(t *testing.T) {
	secrets := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
	ac := Account{ID: "a", Name: "旧名称", Email: "user@example.org", Incoming: Endpoint{"imap.example.org", "993", "user", "TLS"}, Outgoing: Endpoint{"smtp.example.org", "465", "user", "TLS"}}
	cfg := Config{Accounts: []Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	custom := SyncSettings{SelectedFolderSeconds: 37}
	updatedAccount := ac
	updatedAccount.Name = "新名称"
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := st.PutAccount(cfg, updatedAccount, "", "")
		errs <- err
	}()
	go func() {
		defer wg.Done()
		_, err := st.PutSyncSettings(cfg, custom)
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Accounts) != 1 || loaded.Accounts[0].Name != "新名称" ||
		loaded.Sync == nil || loaded.Sync.SelectedFolderSeconds != 37 {
		t.Fatalf("concurrent saves lost one update: %+v sync=%+v", loaded.Accounts, loaded.Sync)
	}
}
