package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestStorePutSyncSettingsPreservesAccountsAndCredentials(t *testing.T) {
	secrets := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
	ac := account.Account{ID: "a", Name: "主邮箱", Email: "user@example.org", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user", Security: "TLS"}, Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"}}
	id := account.Identity{ID: "alias", AccountID: "a", Email: "alias@example.org", Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "alias", Security: "TLS"}}
	cfg := mailcore.Config{Accounts: []account.Account{ac}, Identities: []account.Identity{id}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	next, err := st.PutAccount(cfg, ac, "imap-secret", "smtp-secret")
	if err != nil {
		t.Fatal(err)
	}
	beforeSecrets := len(secrets)
	custom := mailcore.SyncSettings{SelectedFolderSeconds: 45, DraftDebounceMilliseconds: 250}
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
	if got := loaded.EffectiveSync(); got.InboxIdleSafetySeconds != mailcore.DefaultInboxIdleSafetySeconds ||
		got.SelectedFolderSeconds != 45 || got.DraftDebounceMilliseconds != 250 {
		t.Fatalf("unset fields did not use defaults: %+v", got)
	}
	raw, err := st.Keys.ReadFile(st.Path)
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
	cleared, err := st.PutSyncSettings(merged, mailcore.SyncSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Sync != nil {
		t.Fatalf("clearing explicit settings did not restore defaults: %+v", cleared.Sync)
	}
	if got := cleared.EffectiveSync(); got != mailcore.DefaultSyncSettings() {
		t.Fatalf("cleared settings did not use defaults: %+v", got)
	}
	if afterClear, err := st.Load(); err != nil || afterClear.Sync != nil {
		t.Fatalf("cleared Sync section still persisted: %+v %v", afterClear.Sync, err)
	}
	if next, err := st.PutSyncSettings(cleared, mailcore.DefaultSyncSettings()); err != nil || next.Sync != nil {
		t.Fatalf("default-valued overrides were persisted: %+v %v", next.Sync, err)
	}
	// A hand-edited or legacy file with missing Sync section still loads safely.
	if err := os.WriteFile(st.Path, st.Keys.Seal(filepath.Base(st.Path), []byte(`{"Accounts":[{"ID":"a"}]}`)), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := legacy.EffectiveSync(); got != mailcore.DefaultSyncSettings() {
		t.Fatalf("legacy config defaults: %+v", got)
	}
	if err := os.WriteFile(st.Path, st.Keys.Seal(filepath.Base(st.Path), []byte(`{"Sync":{"SelectedFolderSeconds":-2,"BackoffBaseSeconds":700,"BackoffMaxSeconds":600}}`)), 0600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := corrupt.EffectiveSync(); got != mailcore.DefaultSyncSettings() {
		t.Fatalf("invalid hand-edited fields were not sanitized: %+v", got)
	}
}

func TestConcurrentAccountAndSyncSettingsSavesPreserveBoth(t *testing.T) {
	secrets := testutil.Secrets{}
	st := mailcore.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
	ac := account.Account{ID: "a", Name: "旧名称", Email: "user@example.org", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user", Security: "TLS"}, Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"}}
	cfg := mailcore.Config{Accounts: []account.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	custom := mailcore.SyncSettings{SelectedFolderSeconds: 37}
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
