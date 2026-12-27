package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"image/png"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestView(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{})
	tt := ui.NewTester(a.view, 1280, 820)
	if err := tt.Click("设置邮箱"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if tt.HasText("IMAP 服务器") || !tt.HasText("验证并添加") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("邮件地址"); err != nil {
		t.Fatal(err)
	}
	tt.Type("test@163.com")
	if !tt.HasText("已识别 · 网易邮箱") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("查看服务器设置"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " "), "smtp.163.com:465") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "quick")
	if tt.HasText("同时添加发件身份") {
		t.Fatal("primary SMTP must not be optional")
	}
	if err := tt.Click("手动设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("IMAP 服务器") || !tt.HasText("imap.163.com") || !tt.HasText("smtp.163.com") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "manual")
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func capture(t *testing.T, tt *ui.Tester, name string) {
	if os.Getenv("MAILVELL_RENDER") == "" {
		return
	}
	f, err := os.Create("build/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestMailbox(t *testing.T) {
	ac := mc.Account{ID: "x", Name: "工作邮箱", Email: "work@example.org", Incoming: mc.Endpoint{Host: "imap.example.org", Port: "993", Security: "TLS"}, Outgoing: mc.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	cfg := mc.Config{Accounts: []mc.Account{ac}, Identities: []mc.Identity{{ID: "alias", AccountID: "x", Email: "alias@example.net", Outgoing: mc.Endpoint{Host: "smtp.example.net", Port: "587", Security: "STARTTLS"}}}}
	a := newApp(mc.Store{}, cfg)
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX"}, {Name: "Sent"}, {Name: "Archive"}, {Name: "Trash"}}}
	for j := 0; j < 500; j++ {
		b.Items = append(b.Items, mc.Summary{UID: imap.UID(j + 1), Validity: 2, MessageID: fmt.Sprint(j), Subject: fmt.Sprintf("产品计划与进展 · %03d", j), From: "June <june@example.org>", To: "work@example.org, jo@example.org", Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local), Seen: j%2 == 0})
	}
	b.Items[1].Parent = "0"
	a.box.Set(b)
	a.chosen.Set(b.key(b.Items[0]))
	a.message.Set(&mc.Message{Summary: b.Items[0], Body: "早上好，\n\n这是本周的进展报告。\n\nJune"})
	tt := ui.NewTester(a.view, 1080, 700)
	if tt.HasText(b.Items[400].Subject) || !tt.HasText(b.Items[0].Subject) {
		t.Fatal("virtualization", tt.Texts())
	}
	capture(t, tt, "inbox")
	tt.SetDark(true)
	capture(t, tt, "dark")
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("全部回复")
	capture(t, tt, "reply")
	if !strings.Contains(strings.Join(tt.Texts(), " "), "jo@example.org") {
		t.Fatal(tt.Texts())
	}
	click("取消")
	click("搜索")
	tt.Type("499")
	if !tt.HasText(b.Items[499].Subject) || a.chosen.Peek() != b.key(b.Items[0]) {
		t.Fatal(tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyN)
	if !tt.HasText("发送") {
		t.Fatal(tt.Texts())
	}
	click("取消")
	click("账户设置")
	capture(t, tt, "account")
	click("添加发件身份")
	capture(t, tt, "setup")
	if !tt.HasText("SMTP 服务器") || tt.HasText("IMAP 服务器") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

type fakeSecrets struct{ mc.SecretStore }

func (fakeSecrets) Get(string) (string, error) { return "test", nil }
func TestInboxThroughView(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("user", "test")
	for _, folder := range []string{"INBOX", "Archive"} {
		if err := u.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := u.Append("INBOX", strings.NewReader("From: sender@example.org\r\nSubject: Project\r\nContent-Type: text/plain\r\n\r\nLocal message"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go srv.Serve(ln)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{{ID: "local", Name: "Local", Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}}})
	a.client.Roots = roots
	dir := t.TempDir()
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { a.stop(); a.stopPrefetch(); a.disk.Close() }()
	tt := ui.NewTester(a.start, 1200, 750)
	wait := func(text string) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for !tt.HasText(text) {
			if time.Now().After(until) {
				t.Fatal(text, tt.Texts())
			}
			runtime.Gosched()
			tt.Frame()
		}
	}
	wait("Project")
	wait("本地")
	if a.box.Peek().Items[0].Seen {
		t.Fatal("prefetch marked message read")
	}
	original := a.box.Peek()
	items, e := a.client.List(t.Context(), original.Account, "INBOX", 0, 1)
	if e != nil || len(items) != 1 || items[0].Seen {
		t.Fatal("server flags changed during prefetch", e)
	}
	// A truncated cache file must be replaced from IMAP, not rendered.
	files, err := filepath.Glob(filepath.Join(dir, "messages", "*", "*", "*.eml.zst"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing prefetched file", err)
	}
	if err = os.WriteFile(files[0], []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
	wait("标为未读")
	if err := tt.Click("标为未读"); err != nil {
		t.Fatal(err)
	}
	wait("标为已读")
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	wait("选择一封邮件")
	if err := tt.Click("Archive"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("本地")
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	// Close both server and database, then start a fresh UI with no network.
	a.stop()
	a.stopPrefetch()
	srv.Close()
	if err = a.disk.Close(); err != nil {
		t.Fatal(err)
	}
	a = newApp(a.store, *a.config.Peek())
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	tt = ui.NewTester(a.start, 1200, 750)
	if !tt.HasText("Archive") {
		t.Fatal("cached folders missing from first frame", tt.Texts())
	}
	if tt.HasText("Project") {
		t.Fatal("moved mail resurrected")
	}
	if err = tt.Click("Archive"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("本地")
	if err = tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
}
func TestQuickSetupDuplicate(t *testing.T) {
	// Only exercise the local duplicate check. No network should be necessary.
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{{ID: "existing", Email: "test@163.com", Name: "Test"}}})
	tt := ui.NewTester(a.view, 1080, 700)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("添加邮箱")
	click("邮件地址")
	tt.Type("test@163.com")
	click("密码 / 授权码")
	tt.Type("synthetic")
	tt.SetDark(true)
	capture(t, tt, "quick-dark")
	click("验证并添加")
	deadline := time.Now().Add(2 * time.Second)
	for a.locked.Peek() && time.Now().Before(deadline) {
		runtime.Gosched()
		tt.Frame()
	}
	if !strings.Contains(a.status.Peek(), "此邮箱已添加") || len(a.config.Peek().Accounts) != 1 || a.mode.Peek() != "添加邮箱" {
		t.Fatal(tt.Texts())
	}
	click("取消")
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
func TestSenderChoices(t *testing.T) {
	a := mc.Account{ID: "primary", Email: "me@example.org", Outgoing: mc.Endpoint{Host: "default"}}
	cfg := mc.Config{Accounts: []mc.Account{a}, Identities: []mc.Identity{
		{ID: "other", AccountID: "other", Email: "unrelated@example.org"},
		{ID: "alias", AccountID: a.ID, Email: "alias@example.net"},
		{ID: "same", AccountID: a.ID, Email: a.Email},
	}}
	senders, j := senderChoices(cfg, a, nil)
	if len(senders) != 3 || j != 0 || senders[0].Outgoing.Host != "default" {
		t.Fatal(senders, j)
	}
	_, j = senderChoices(cfg, a, &mc.Summary{To: "alias@example.net", Cc: a.Email})
	if j != 1 {
		t.Fatal("reply should use matching alias")
	}
	_, j = senderChoices(cfg, a, &mc.Summary{To: a.Email})
	if j != 0 {
		t.Fatal("same address must prefer account SMTP")
	}
}

type testKeyring map[string]string

func (s testKeyring) Get(key string) (string, error) { return s[key], nil }
func (s testKeyring) Set(key, v string) error        { s[key] = v; return nil }
func (s testKeyring) Delete(key string) error        { delete(s, key); return nil }

func TestManualAccountThenExtraIdentity(t *testing.T) {
	keys := testKeyring{}
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	a := newApp(st, mc.Config{})
	defer a.stop()
	tt := ui.NewTester(a.view, 1080, 700)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	fill := func(label, value string) { t.Helper(); click(label); tt.Type(value) }
	save := func() {
		t.Helper()
		click("保存")
		until := time.Now().Add(4 * time.Second)
		for a.locked.Peek() && time.Now().Before(until) {
			runtime.Gosched()
			tt.Frame()
		}
		if a.mode.Peek() != "" {
			t.Fatal(tt.Texts())
		}
	}
	addAccount := func(email string) {
		t.Helper()
		click("添加邮箱")
		click("手动设置")
		fill("邮件地址", email)
		fill("IMAP 服务器", "127.0.0.1")
		fill("SMTP 服务器", "127.0.0.1")
		fill("收信密码", "read-code")
		fill("发信密码", "send-code")
		save()
	}
	addAccount("local@example.org")
	cfg, err := st.Load()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 0 || len(keys) != 2 {
		t.Fatal("incomplete account", err)
	}
	click("写邮件")
	if !strings.Contains(strings.Join(tt.Texts(), " "), "账户默认") {
		t.Fatal(tt.Texts())
	}
	click("取消")
	click("账户设置")
	click("添加发件身份")
	if !tt.HasText("邮箱账户") || tt.HasText("邮件地址") {
		t.Fatal(tt.Texts())
	}
	fields := strings.Join(tt.Texts(), " ")
	if !tt.HasText("发件邮箱地址") || strings.Index(fields, "发件邮箱地址") >= strings.Index(fields, "显示名称（可选）") {
		t.Fatal("expected sender address before optional name", fields)
	}
	fill("SMTP 服务器", "relay.example.org")
	fill("发信密码", "additional")
	click("保存")
	if !tt.HasText("请填写发件邮箱地址") || a.locked.Peek() || len(keys) != 2 {
		t.Fatal("missing sender address should block saving", tt.Texts())
	}
	fill("发件邮箱地址", "alias@example.org")
	save()
	cfg, err = st.Load()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 1 || len(keys) != 3 || cfg.Identities[0].AccountID != cfg.Accounts[0].ID {
		t.Fatal("extra sender not attached", err)
	}
	if cfg.Identities[0].Email != "alias@example.org" {
		t.Fatal("missing sender alias")
	}
	addAccount("second@example.org")
	if tt.HasText("添加发件身份") {
		t.Fatal("unexpected identity shortcut in inbox")
	}
	click("账户设置")
	click("添加发件身份")
	if !tt.HasText("second@example.org") {
		t.Fatal(tt.Texts())
	}
	click("second@example.org")
	tt.Type("changed")
	if tt.HasText("local@example.org") || !tt.HasText("second@example.org") {
		t.Fatal("mailbox must be read-only", tt.Texts())
	}
	fill("发件邮箱地址", "second@example.org")
	fill("SMTP 服务器", "other.example.org")
	fill("发信密码", "other")
	save()
	cfg, err = st.Load()
	if err != nil || len(cfg.Identities) != 2 {
		t.Fatal("missing second identity", err)
	}
	sender := cfg.Identities[1]
	if sender.AccountID != cfg.Accounts[1].ID || sender.Email != "second@example.org" || sender.Outgoing.Username != sender.Email {
		t.Fatal("wrong mailbox or SMTP login", sender)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
