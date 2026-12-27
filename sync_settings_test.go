package main

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/imapmock"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestSyncSettingsUIValidationPersistenceAndRestore(t *testing.T) {
	dir := t.TempDir()
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: fakeSecrets{}}
	ac := mc.Account{ID: "local", Name: "本机邮箱", Email: "user@example.org"}
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	loadedConfig, err := st.Load()
	if err != nil || loadedConfig.Sync != nil {
		t.Fatalf("old config did not load without Sync: %+v %v", loadedConfig, err)
	}
	a := newApp(st, loadedConfig)
	a.box.Set(&mailbox{Account: loadedConfig.Accounts[0], Folder: "INBOX"})
	defer a.stopSync()
	tt := ui.NewTester(a.view, 1280, 1000)
	t.Cleanup(tt.Close)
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
		tt.Key(ui.Ctrl, ui.KeyA)
		tt.Type(value)
		tt.Frame()
	}
	click("设置")
	click("同步与自动保存")
	p := a.syncPanelFor()
	if !a.syncOpen.Peek() {
		t.Fatal("sync settings category not selected")
	}
	for _, label := range []string{
		"收件箱 IDLE 安全核对", "无 IDLE 收件箱轮询", "当前文件夹检查",
		"其他文件夹低频检查", "文件夹列表刷新", "IDLE 单次最长等待",
		"失败退避起点", "失败退避上限", "同步任务超时", "草稿自动保存防抖",
	} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing setting %q: %v", label, tt.Texts())
		}
	}
	if p.inboxSafety.Peek() != "900" || p.inboxPoll.Peek() != "180" ||
		p.selectedFolder.Peek() != "180" || p.otherFolder.Peek() != "900" ||
		p.folderList.Peek() != "900" || p.idleWait.Peek() != "1200" ||
		p.backoffBase.Peek() != "5" || p.backoffMax.Peek() != "300" ||
		p.jobTimeout.Peek() != "180" || p.draftDebounce.Peek() != "800" {
		t.Fatalf("old config did not display defaults: %+v", []string{
			p.inboxSafety.Peek(), p.inboxPoll.Peek(), p.selectedFolder.Peek(), p.otherFolder.Peek(),
			p.folderList.Peek(), p.idleWait.Peek(), p.backoffBase.Peek(), p.backoffMax.Peek(),
			p.jobTimeout.Peek(), p.draftDebounce.Peek(),
		})
	}
	// Zero/negative/out-of-range values are rejected with a specific reason.
	replace("收件箱 IDLE 安全核对", "0")
	click("保存并应用")
	waitUI(t, tt, "zero rejected", func() bool {
		return strings.Contains(p.note.Peek(), "收件箱 IDLE 安全核对") &&
			strings.Contains(p.note.Peek(), "30–86400") && !a.locked.Peek()
	})
	if cfg, err := st.Load(); err != nil || cfg.Sync != nil {
		t.Fatalf("invalid zero value was persisted: %+v %v", cfg.Sync, err)
	}
	replace("收件箱 IDLE 安全核对", "900")
	replace("失败退避起点", "600")
	replace("失败退避上限", "300")
	click("保存并应用")
	waitUI(t, tt, "reversed backoff rejected", func() bool {
		return strings.Contains(p.note.Peek(), "失败退避上限不能小于起点") && !a.locked.Peek()
	})
	replace("失败退避起点", "999999999999999999999999")
	click("保存并应用")
	waitUI(t, tt, "overflow rejected", func() bool {
		return strings.Contains(p.note.Peek(), "失败退避起点") &&
			strings.Contains(p.note.Peek(), "超出可保存范围") && !a.locked.Peek()
	})
	if cfg, err := st.Load(); err != nil || cfg.Sync != nil {
		t.Fatalf("invalid overflow value was persisted: %+v %v", cfg.Sync, err)
	}
	replace("失败退避起点", "5")
	replace("失败退避上限", "300")
	replace("当前文件夹检查", "45")
	tt.Scroll(ui.Point{X: 850, Y: 560}, 0, 500)
	tt.Frame()
	replace("草稿自动保存防抖", "250")
	click("保存并应用")
	waitUI(t, tt, "valid settings saved and applied", func() bool {
		sync := a.config.Peek().Sync
		return sync != nil && sync.SelectedFolderSeconds == 45 &&
			sync.DraftDebounceMilliseconds == 250 && p.note.Peek() == "已保存并立即生效" &&
			!a.locked.Peek()
	})
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sync == nil || loaded.Sync.SelectedFolderSeconds != 45 || loaded.Sync.DraftDebounceMilliseconds != 250 ||
		loaded.Sync.InboxIdleSafetySeconds != 900 || len(loaded.Accounts) != 1 || loaded.Accounts[0].ID != "local" {
		t.Fatalf("saved sync settings: %+v", loaded)
	}
	click("恢复默认")
	waitUI(t, tt, "restore defaults applied", func() bool {
		sync := a.config.Peek().Sync
		return sync != nil && *sync == mc.DefaultSyncSettings() &&
			p.selectedFolder.Peek() == "180" && p.draftDebounce.Peek() == "800" &&
			p.note.Peek() == "已保存并立即生效" && !a.locked.Peek()
	})
	loaded, err = st.Load()
	if err != nil || loaded.Sync == nil || *loaded.Sync != mc.DefaultSyncSettings() {
		t.Fatalf("defaults not persisted: %+v %v", loaded.Sync, err)
	}
	checkClean(t, tt)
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
	srv.Append("INBOX", mockMessage("Initial", "Initial body"))
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	days := 0
	ac := mc.Account{
		ID: "local", Name: "Local", Email: "user@example.org",
		Incoming:    mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing:    mc.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"},
		OfflineDays: &days,
	}
	initial := mc.DefaultSyncSettings()
	initial.InboxIdleSafetySeconds = 1800
	initial.InboxPollSeconds = 1800
	initial.SelectedFolderSeconds = 1800
	initial.OtherFolderSeconds = 1800
	initial.FolderListSeconds = 1800
	dir := t.TempDir()
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: fakeSecrets{}}
	cfg := mc.Config{Accounts: []mc.Account{ac}, Sync: &initial}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	disk, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.client.Roots = roots
	a.disk = disk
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
	srv.Append("INBOX", mockMessage("Runtime applied", "Runtime body"))
	// Keep the selected folder far from its old due time so only a live
	// policy update can make the worker check it promptly.
	time.Sleep(120 * time.Millisecond)
	if envHasSubject(t, a, "INBOX", "Runtime applied") {
		t.Fatal("long configured interval was not honored before settings change")
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("设置")
	click("同步与自动保存")
	click("当前文件夹检查")
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("5")
	tt.Frame()
	click("保存并应用")
	waitUI(t, tt, "settings persisted", func() bool {
		sync := a.config.Peek().Sync
		return sync != nil && sync.SelectedFolderSeconds == 5 && !a.locked.Peek()
	})
	click("完成")
	waitUILimit(t, tt, "worker adopts shorter interval without reconnect", 8*time.Second, func() bool {
		return envHasSubject(t, a, "INBOX", "Runtime applied") && tt.HasText("Runtime applied")
	})
	if srv.CommandCount("LOGIN") != 0 {
		t.Fatalf("runtime settings change reconnected the worker: %v", srv.Commands())
	}
	if a.queuePending.Peek() != 0 || a.queueFailed.Peek() != 0 {
		t.Fatalf("queue state changed unexpectedly: pending=%d failed=%d", a.queuePending.Peek(), a.queueFailed.Peek())
	}
	checkClean(t, tt)
}

func envHasSubject(t *testing.T, a *app, folder, subject string) bool {
	t.Helper()
	if a.disk == nil {
		return false
	}
	page, err := a.disk.Load(t.Context(), a.box.Peek().Account, folder, 0, 100)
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
