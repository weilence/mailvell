package app

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http/httptest"

	"github.com/weilence/mailvell/internal/testutil"

	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func TestSyncSettingsUIValidationPersistenceAndRestore(t *testing.T) {
	dir := t.TempDir()
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: fakeSecrets{}}
	ac := account.Account{ID: "local", Name: "本机邮箱", Email: "user@example.org"}
	cfg := mc.Config{Accounts: []account.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	loadedConfig, err := st.Load()
	if err != nil || loadedConfig.Sync != nil {
		t.Fatalf("old config did not load without Sync: %+v %v", loadedConfig, err)
	}
	a := newApp(st, loadedConfig)
	a.Box.Set(&mailbox{Account: loadedConfig.Accounts[0], Folder: "INBOX"})
	defer a.stopSync()
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1280, 1000)
	t.Cleanup(tt.Close)
	mainTester := tt
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	replace := func(label, value string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(value)
		tt.Frame()
	}
	clear := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
	}
	settingsWin, stTester := openSettingsWindow(t, mainTester, h)
	tt = stTester
	tt.Resize(1280, 1000)
	tt.Frame()
	t.Cleanup(tt.Close)
	click("同步与自动保存")
	p := a.State.SyncPanelFor()
	if !a.SyncOpen.Peek() {
		t.Fatal("sync settings category not selected")
	}
	defaults := mc.DefaultSyncSettings()
	for _, field := range p.Fields() {
		if _, ok := tt.Find(field.Label); !ok {
			t.Fatalf("missing setting %q: %v", field.Label, tt.Texts())
		}
		access, ok := tt.AccessByRole(ui.RoleTextField, field.Label)
		if !ok {
			t.Fatalf("missing text field for %q", field.Label)
		}
		if access.Value != "" || field.Signal.Peek() != "" {
			t.Fatalf("unset %s displayed a value instead of a placeholder: %q / %q", field.Label, access.Value, field.Signal.Peek())
		}
		want := strconv.Itoa(field.Def)
		if access.Placeholder != want || field.Def != field.Get(defaults) {
			t.Fatalf("%s placeholder/default mismatch: access=%q def=%d get=%d", field.Label, access.Placeholder, field.Def, field.Get(defaults))
		}
	}
	// Zero/negative/out-of-range values are rejected with a specific reason.
	replace("收件箱 IDLE 安全核对", "0")
	click("保存并应用")
	waitUI(t, tt, "zero rejected", func() bool {
		return strings.Contains(p.Note.Peek(), "收件箱 IDLE 安全核对") &&
			strings.Contains(p.Note.Peek(), "不能为 0") &&
			strings.Contains(p.Note.Peek(), "留空可使用默认值") && !a.Locked.Peek()
	})
	if cfg, err := st.Load(); err != nil || cfg.Sync != nil {
		t.Fatalf("invalid zero value was persisted: %+v %v", cfg.Sync, err)
	}
	clear("收件箱 IDLE 安全核对")
	replace("失败退避起点", "600")
	replace("失败退避上限", "300")
	click("保存并应用")
	waitUI(t, tt, "reversed backoff rejected", func() bool {
		return strings.Contains(p.Note.Peek(), "失败退避上限不能小于起点") && !a.Locked.Peek()
	})
	replace("失败退避起点", "999999999999999999999999")
	click("保存并应用")
	waitUI(t, tt, "overflow rejected", func() bool {
		return strings.Contains(p.Note.Peek(), "失败退避起点") &&
			strings.Contains(p.Note.Peek(), "超出可保存范围") && !a.Locked.Peek()
	})
	if cfg, err := st.Load(); err != nil || cfg.Sync != nil {
		t.Fatalf("invalid overflow value was persisted: %+v %v", cfg.Sync, err)
	}
	clear("失败退避起点")
	clear("失败退避上限")
	replace("当前文件夹检查", "45")
	tt.Scroll(ui.Point{X: 850, Y: 560}, 0, 500)
	tt.Frame()
	replace("草稿自动保存防抖", "250")
	click("保存并应用")
	waitUI(t, tt, "valid settings saved and applied", func() bool {
		sync := a.Config.Peek().Sync
		return sync != nil && sync.SelectedFolderSeconds == 45 &&
			sync.DraftDebounceMilliseconds == 250 && sync.InboxIdleSafetySeconds == 0 &&
			sync.OtherFolderSeconds == 0 && sync.BackoffBaseSeconds == 0 && sync.BackoffMaxSeconds == 0 &&
			a.Config.Peek().EffectiveSync().InboxIdleSafetySeconds == mc.DefaultInboxIdleSafetySeconds &&
			p.Note.Peek() == "已保存并立即生效" &&
			!a.Locked.Peek()
	})
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sync == nil || loaded.Sync.SelectedFolderSeconds != 45 || loaded.Sync.DraftDebounceMilliseconds != 250 ||
		loaded.Sync.InboxIdleSafetySeconds != 0 || loaded.Sync.OtherFolderSeconds != 0 ||
		len(loaded.Accounts) != 1 || loaded.Accounts[0].ID != "local" {
		t.Fatalf("saved sync settings: %+v", loaded)
	}
	effective := defaults
	effective.SelectedFolderSeconds = 45
	effective.DraftDebounceMilliseconds = 250
	if got := loaded.EffectiveSync(); got != effective {
		t.Fatalf("omitted fields did not use defaults: %+v", got)
	}
	raw, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Sync map[string]int `json:"Sync"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Sync) != 2 || stored.Sync["SelectedFolderSeconds"] != 45 ||
		stored.Sync["DraftDebounceMilliseconds"] != 250 {
		t.Fatalf("unset defaults were written to mailboxes.json: %v", stored.Sync)
	}
	click("恢复默认")
	waitUI(t, tt, "restore defaults applied", func() bool {
		sync := a.Config.Peek().Sync
		return sync == nil && p.SelectedFolder.Peek() == "" && p.DraftDebounce.Peek() == "" &&
			p.InboxSafety.Peek() == "" &&
			a.Config.Peek().EffectiveSync() == defaults &&
			p.Note.Peek() == "已恢复默认并立即生效" && !a.Locked.Peek()
	})
	loaded, err = st.Load()
	if err != nil || loaded.Sync != nil {
		t.Fatalf("restore defaults still persisted overrides: %+v %v", loaded.Sync, err)
	}
	if got := loaded.EffectiveSync(); got != defaults {
		t.Fatalf("restored config effective defaults: %+v", got)
	}
	raw, err = st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"Sync"`) {
		t.Fatalf("restored defaults were written as explicit values: %s", raw)
	}
	tt.Scroll(ui.Point{X: 850, Y: 560}, 0, -1000)
	tt.Frame()
	for _, field := range p.Fields() {
		access, ok := tt.AccessByRole(ui.RoleTextField, field.Label)
		if !ok {
			t.Fatalf("missing text field for %q after restore", field.Label)
		}
		if access.Value != "" || access.Placeholder != strconv.Itoa(field.Def) || field.Signal.Peek() != "" {
			t.Fatalf("after restore %s shows value=%q placeholder=%q signal=%q", field.Label, access.Value, access.Placeholder, field.Signal.Peek())
		}
	}
	if !settingsWin.IsDestroyed() && !tt.HasText("同步与自动保存") {
		t.Fatal("settings window lost its page while editing")
	}
	checkClean(t, mainTester, tt)
}

func TestSyncSettingsRuntimeApplyWithoutReconnect(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	srv, err := imapmock.Start(imapmock.Options{
		TLSConfig: &tls.Config{Certificates: cert.TLS.Certificates},
		Caps:      []string{"IMAP4rev1", "CONDSTORE", "IDLE"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	host, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	srv.CreateFolder("INBOX")
	srv.Append("INBOX", imapmock.NewMessage("Initial", "Initial body"))
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	days := 0
	ac := account.Account{
		ID: "local", Name: "Local", Email: "user@example.org",
		Incoming:    account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing:    account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"},
		OfflineDays: &days,
	}
	initial := mc.SyncSettings{
		InboxIdleSafetySeconds: 1800, InboxPollSeconds: 1800,
		SelectedFolderSeconds: 1800, OtherFolderSeconds: 1800, FolderListSeconds: 1800,
	}
	dir := t.TempDir()
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: fakeSecrets{}}
	cfg := mc.Config{Accounts: []account.Account{ac}, Sync: &initial}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.client.Roots = roots
	a.disk = disk
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.start, 1200, 800)
	t.Cleanup(func() {
		a.stopSync()
		a.stopPrefetch()
		a.stopQueue()
		disk.Close()
		tt.Close()
	})
	waitUI(t, tt, "initial sync", func() bool {
		return envHasSubject(t, a, "INBOX", "Initial") && tt.HasText("Initial")
	})
	if srv.CommandCount("LOGIN") != 1 {
		t.Fatalf("initial login count: %v", srv.Commands())
	}
	waitUI(t, tt, "initial IDLE", func() bool { return srv.IdleCount() > 0 })
	srv.ResetCommands()
	srv.Append("INBOX", imapmock.NewMessage("Runtime applied", "Runtime body"))
	// Keep the selected folder far from its old due time so only a live
	// policy update can make the worker check it promptly.
	time.Sleep(120 * time.Millisecond)
	if envHasSubject(t, a, "INBOX", "Runtime applied") {
		t.Fatal("long configured interval was not honored before settings change")
	}
	settingsWin, sw := openSettingsWindow(t, tt, h)
	settingsClick := func(label string) {
		t.Helper()
		if err := sw.Click(label); err != nil {
			t.Fatal(err, sw.Texts())
		}
	}
	settingsClick("同步与自动保存")
	settingsClick("当前文件夹检查")
	sw.Key(ui.Cmd, ui.KeyA)
	sw.Type("5")
	sw.Frame()
	settingsClick("保存并应用")
	waitUI(t, sw, "settings persisted", func() bool {
		sync := a.Config.Peek().Sync
		return sync != nil && sync.SelectedFolderSeconds == 5 && !a.Locked.Peek()
	})
	settingsWin.Close()
	if !settingsWin.IsDestroyed() || !tt.HasText("Initial") {
		t.Fatal("closing settings must leave the mail view in place")
	}
	uitest.WaitLimit(t, tt, "worker adopts shorter interval without reconnect", 8*time.Second, func() bool {
		return envHasSubject(t, a, "INBOX", "Runtime applied") && tt.HasText("Runtime applied")
	})
	if srv.CommandCount("LOGIN") != 0 {
		t.Fatalf("runtime settings change reconnected the worker: %v", srv.Commands())
	}
	if a.QueuePending.Peek() != 0 || a.QueueFailed.Peek() != 0 {
		t.Fatalf("queue state changed unexpectedly: pending=%d failed=%d", a.QueuePending.Peek(), a.QueueFailed.Peek())
	}
	checkClean(t, tt, sw)
}

func envHasSubject(t *testing.T, a *app, folder, subject string) bool {
	t.Helper()
	if a.disk == nil {
		return false
	}
	page, err := a.disk.Load(t.Context(), a.Box.Peek().Account, folder, 0, 100)
	if err != nil {
		return false
	}
	for _, item := range page.Items {
		if item.Subject == subject {
			return true
		}
	}
	return false
}
