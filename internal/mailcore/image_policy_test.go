package mailcore

import (
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestRemoteImageSenderPolicy(t *testing.T) {
	st := Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := Config{Accounts: []account.Account{{ID: "one"}, {ID: "two"}}}
	if cfg.AllowsRemoteImages("one", "Alice <alice@example.org>") {
		t.Fatal("remote images should be blocked by default")
	}
	next, err := st.PutImageSender(cfg, "one", "Alice <alice@EXAMPLE.org>", true)
	if err != nil {
		t.Fatal(err)
	}
	if !next.AllowsRemoteImages("one", "Different Name <alice@example.org>") || next.AllowsRemoteImages("two", "alice@example.org") || next.AllowsRemoteImages("one", "Alice <other@example.org>") || next.AllowsRemoteImages("one", "alice@example.org, other@example.org") {
		t.Fatal("sender rule did not match exact account/mailbox")
	}
	saved, err := st.Load()
	if err != nil || !saved.AllowsRemoteImages("one", "alice@example.org") {
		t.Fatal("rule did not persist", err)
	}
	saved, err = st.PutSyncSettings(saved, SyncSettings{})
	if err != nil || !saved.AllowsRemoteImages("one", "alice@example.org") {
		t.Fatal("saving sync settings lost rule", err)
	}
	next, err = st.PutImageSender(saved, "one", "alice@example.org", false)
	if err != nil || next.AllowsRemoteImages("one", "alice@example.org") {
		t.Fatal("rule was not revoked", err)
	}
}

func TestImageProxyPersistence(t *testing.T) {
	st := Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := Config{Accounts: []account.Account{{ID: "one"}}}
	if cfg.EffectiveImageProxy().Mode != ImageProxySystem {
		t.Fatal("default should be system")
	}
	settings := ImageProxySettings{Mode: ImageProxyManual, URL: "http://127.0.0.1:7897"}
	next, err := st.PutImageProxy(cfg, settings)
	if err != nil || next.EffectiveImageProxy() != settings {
		t.Fatal(err, next)
	}
	next, err = st.PutImageSender(next, "one", "sender@example.org", true)
	if err != nil || next.EffectiveImageProxy() != settings {
		t.Fatal("image trust changed proxy", err)
	}
	next, err = st.PutSyncSettings(next, SyncSettings{})
	if err != nil || next.EffectiveImageProxy() != settings {
		t.Fatal("sync settings changed proxy", err)
	}
	next, err = st.Load()
	if err != nil || next.EffectiveImageProxy() != settings {
		t.Fatal("proxy not persisted", err)
	}
	if _, err = st.PutImageProxy(next, ImageProxySettings{Mode: ImageProxyManual, URL: "file:///secret"}); err == nil {
		t.Fatal("invalid proxy accepted")
	}
}
func TestNativeProxyRestrictions(t *testing.T) {
	for _, raw := range []string{"socks5://127.0.0.1:1080", "https://127.0.0.1:443", "http://example.org:80", "http://127.0.0.1:0", "http://user@127.0.0.1:80"} {
		if (ImageProxySettings{Mode: ImageProxyManual, URL: raw}).Validate() == nil {
			t.Fatal(raw)
		}
	}
}

func TestImageModePersistence(t *testing.T) {
	st := Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := Config{Accounts: []account.Account{{ID: "one"}, {ID: "two"}}, ImageModes: map[string]string{"one": "unexpected", "missing": ImageAll}}
	if cfg.ImageMode("missing") != ImageStrict || cfg.ImageMode("one") != ImageStrict {
		t.Fatal("invalid mode granted access")
	}
	for _, mode := range []string{ImageSmart, ImageAll, ImageStrict} {
		ext := ExternalResources{Styles: mode == ImageSmart, Fonts: mode == ImageAll}
		next, err := st.PutResourceSettings(cfg, "one", mode, ext)
		if err != nil || next.ImageMode("one") != mode || cfg.ImageMode("one") != ImageStrict {
			t.Fatal(mode, err)
		}
		saved, err := st.Load()
		if err != nil || saved.External["one"] != ext || saved.ImageMode("one") != mode || saved.ImageMode("two") != ImageStrict || len(saved.ImageSenders) != 0 {
			t.Fatal(mode, err)
		}
	}
	if _, err := st.PutResourceSettings(cfg, "one", "bad", ExternalResources{}); err == nil {
		t.Fatal("invalid mode saved")
	}
	if _, err := st.PutResourceSettings(cfg, "missing", ImageAll, ExternalResources{}); err == nil {
		t.Fatal("unknown account")
	}
}

func TestTrackerSourcePersistence(t *testing.T) {
	st := Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := Config{Accounts: []account.Account{{ID: "one"}, {ID: "two"}}}
	rule := TrackerSource{"one", "sender@example.org", "pixels.example.org"}
	for range 2 {
		if _, err := st.PutTrackerSource(cfg, rule, true); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := st.Load()
	if err != nil || len(saved.TrackerSources) != 1 || len(saved.TrackerHosts("one", rule.Sender)) != 1 ||
		len(saved.TrackerHosts("two", rule.Sender)) != 0 || len(saved.TrackerHosts("one", "other@example.org")) != 0 ||
		saved.AllowsRemoteImages("one", rule.Sender) {
		t.Fatal("grant scope", err)
	}
	bad := rule
	bad.Host = "*.example.org"
	if _, err = st.PutTrackerSource(saved, bad, true); err == nil {
		t.Fatal("accepted wildcard")
	}
	if _, err = st.PutTrackerSource(cfg, rule, false); err != nil {
		t.Fatal(err)
	}
	saved, err = st.Load()
	if err != nil || len(saved.TrackerSources) != 0 {
		t.Fatal("revoke", err)
	}
}
