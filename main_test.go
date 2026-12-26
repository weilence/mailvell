package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"image/png"
	"net"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestView(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{})
	tt := ui.NewTester(a.view, 1280, 820)
	if err := tt.Click("设置收件箱"); err != nil {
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
	if err := tt.Click("同时添加发件身份"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(tt.Texts(), " "), "smtp.163.com") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("手动设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("IMAP 服务器") || !tt.HasText("imap.163.com") {
		t.Fatal(tt.Texts())
	}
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
	ac := mc.Account{ID: "x", Name: "工作邮箱", Email: "work@example.org"}
	cfg := mc.Config{Accounts: []mc.Account{ac}, Identities: []mc.Identity{{AccountID: "x", Email: "work@example.org"}, {AccountID: "x", Email: "alias@example.net"}}}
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
	click("添加发件身份")
	capture(t, tt, "setup")
	if !tt.HasText("SMTP 服务器") {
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
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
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
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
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
