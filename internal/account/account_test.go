package account

import (
	"bytes"
	"encoding/json"
	"slices"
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
