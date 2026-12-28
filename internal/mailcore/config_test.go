package mailcore

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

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
