package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"image/png"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

func TestView(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{})
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1280, 820)
	if err := tt.Click("添加邮箱"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if !tt.HasText("欢迎使用 Mailvell") || h.count() != 1 {
		t.Fatalf("main view was replaced or no account window opened: %v", tt.Texts())
	}
	accountsWin := h.last()
	if accountsWin.spec.title != "Mailvell 账号管理" || accountsWin.spec.parent != h.main || accountsWin.spec.modal || accountsWin.spec.frameless != customTitleBar {
		t.Fatalf("account management window options wrong: %+v", accountsWin.spec)
	}
	dt := accountsWin.testerNow()
	if !dt.HasText("新邮箱") || dt.HasText("IMAP 服务器") || !dt.HasText("验证并添加") || !dt.HasText("手动设置") {
		t.Fatal(dt.Texts())
	}
	if err := dt.Click("邮件地址"); err != nil {
		t.Fatal(err)
	}
	dt.Type("test@163.com")
	if !dt.HasText("已识别 · 网易邮箱") {
		t.Fatal(dt.Texts())
	}
	if !strings.Contains(strings.Join(dt.Texts(), " "), "smtp.163.com:465") {
		t.Fatal(dt.Texts())
	}
	capture(t, dt, "quick")
	if dt.HasText("同时添加发件身份") {
		t.Fatal("primary SMTP must not be optional")
	}
	if err := dt.Click("手动设置"); err != nil {
		t.Fatal(err, dt.Texts())
	}
	if !dt.HasText("IMAP 服务器") || !dt.HasText("imap.163.com") || !dt.HasText("smtp.163.com") || !dt.HasText("保存并添加") {
		t.Fatal(dt.Texts())
	}
	capture(t, dt, "manual")
	if err := dt.Click("取消"); err != nil {
		t.Fatal(err, dt.Texts())
	}
	if a.NewAccountEditor != nil || accountsWin.IsDestroyed() || !dt.HasText("还没有邮箱账户") || !tt.HasText("欢迎使用 Mailvell") {
		t.Fatal("cancel must discard only the draft and keep the account window and mail view")
	}
	accountsWin.Close()
	dt.Frame()
	if !accountsWin.IsDestroyed() || a.accountsOpen() {
		t.Fatal("完成 must close the account window")
	}
	checkClean(t, tt, dt)
	if len(h.windows) != 1 {
		t.Fatalf("account window was duplicated: %d", len(h.windows))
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

func TestWindowBar(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{})
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1080, 700)
	check := func(width, height float32) {
		t.Helper()
		r, ok := tt.Find("设置")
		if !ok || r.X > 100 || r.Y < height-100 {
			t.Fatal("settings missing from sidebar footer", r)
		}
		for _, name := range []string{"关闭", "最大化", "最小化"} {
			if !customTitleBar {
				if _, ok := tt.Find(name); ok {
					t.Fatal("duplicate title bar", name)
				}
				continue
			}
			r, ok := tt.Find(name)
			if !ok || r.Y != 0 || r.X+r.W != width || r.H != 36 {
				t.Fatalf("unexpected window control %s: %v", name, r)
			}
			width = r.X
		}
	}
	check(1080, 700)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	st := h.lastTester()
	if !st.HasText("阅读与外观") || !st.HasText("存储与缓存") || !st.HasText("同步与自动保存") || st.HasText("添加邮箱") {
		t.Fatal(st.Texts())
	}
	if _, ok := st.Find("完成"); ok {
		t.Fatal("settings should use window controls instead of a Done button", st.Texts())
	}
	if !tt.HasText("欢迎使用 Mailvell") {
		t.Fatal("settings replaced the main view", tt.Texts())
	}
	tt.Resize(1280, 820)
	check(1280, 820)
	tt.Key(ui.Cmd, ui.KeyComma)
	if h.last().focusCount != 1 {
		t.Fatal("settings shortcut did not refocus the window")
	}
	checkClean(t, tt, st)
}

func TestReaderKeepsPosition(t *testing.T) {
	ac := mc.Account{ID: "a", Email: "user@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	first := mc.Summary{UID: 1, Validity: 1, Subject: strings.Repeat("季度项目进展 / Quarterly report ", 8), To: ac.Email, Cc: "team@example.org"}
	b := mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{first, {UID: 2, Validity: 1}}}
	a.Box.Set(&b)
	a.Chosen.Set(b.Key(first))
	a.Message.Set(&mc.Message{Summary: first, Body: strings.Repeat("邮件内容\n", 100)})
	tt := ui.NewTester(a.view, 1080, 700)
	if err := tt.Click("详情"); err != nil {
		t.Fatal(err)
	}
	before, ok := tt.Find("收起")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.Scroll(ui.Point{X: 800, Y: 500}, 0, 80)
	scrolled, _ := tt.Find("收起")
	if scrolled.Y >= before.Y {
		t.Fatal("reader did not scroll", before, scrolled)
	}
	next := b
	next.Items = append([]mc.Summary(nil), b.Items...)
	next.Items[1].Cached = true
	a.publish(&next)
	tt.Frame()
	if after, ok := tt.Find("收起"); !ok || after.Y != scrolled.Y {
		t.Fatal("reader reset after prefetch", scrolled, after)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestMailbox(t *testing.T) {
	ac := mc.Account{ID: "x", Name: "工作邮箱", Email: "work@example.org", Incoming: mc.Endpoint{Host: "imap.example.org", Port: "993", Security: "TLS"}, Outgoing: mc.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	cfg := mc.Config{Accounts: []mc.Account{ac}, Identities: []mc.Identity{{ID: "alias", AccountID: "x", Email: "alias@example.net", Outgoing: mc.Endpoint{Host: "smtp.example.net", Port: "587", Security: "STARTTLS"}}}}
	a := newApp(mc.Store{}, cfg)
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}, {Name: "Sent", Selectable: true}, {Name: "Archive", Selectable: true}, {Name: "Trash", Selectable: true}, {Name: "Projects"}}}
	for j := 0; j < 500; j++ {
		b.Items = append(b.Items, mc.Summary{UID: imap.UID(j + 1), Validity: 2, MessageID: fmt.Sprint(j), Subject: fmt.Sprintf("产品计划与进展 · %03d", j), From: "June <june@example.org>", To: "work@example.org, jo@example.org", Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local), Seen: j%2 == 0})
	}
	b.Items[1].Parent = "0"
	b.Folders[0].CountKnown, b.Folders[0].Unseen = true, 250
	b.Items[0].Cc = "team@example.org"
	b.Items[0].Cached = true
	a.Box.Set(b)
	a.Chosen.Set(b.Key(b.Items[0]))
	a.Message.Set(&mc.Message{Summary: b.Items[0], Body: "早上好，\n\n这是本周的进展报告。\n\nJune"})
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
	click("详情")
	if !tt.HasText("抄送  team@example.org") {
		t.Fatal(tt.Texts())
	}
	click("收起")
	tt.SetSystemMenus(true)
	click("移动到")
	if strings.Join(tt.Menu(), ",") != "已发送,归档,已删除" {
		t.Fatal(tt.Menu())
	}
	tt.CloseMenu()
	tt.Resize(1280, 820)
	if !tt.HasText("全部回复") || tt.HasText("更多") {
		t.Fatal(tt.Texts())
	}
	capture(t, tt, "wide")
	tt.Resize(1080, 700)
	a.SideWidth.Set(360)
	a.ListWidth.Set(580)
	tt.Frame()
	tt.Frame()
	if rect, ok := tt.Find("更多"); !ok || rect.X+rect.W > 1080 || rect.W < 32 {
		t.Fatal("toolbar overflow", rect)
	}
	capture(t, tt, "compact")
	click("更多")
	if err := tt.ChooseMenuItem("全部回复"); err != nil {
		t.Fatal(err)
	}
	replyWin := h.last()
	if replyWin.spec.title != "全部回复" || replyWin.spec.modal || replyWin.spec.frameless != customTitleBar {
		t.Fatalf("reply window options: title=%q modal=%v frameless=%v", replyWin.spec.title, replyWin.spec.modal, replyWin.spec.frameless)
	}
	rt := h.lastTester()
	capture(t, rt, "reply")
	if !strings.Contains(strings.Join(rt.Texts(), " "), "jo@example.org") {
		t.Fatal(rt.Texts())
	}
	replyWin.closeFromTitleBar(t, "关闭")
	if !replyWin.IsDestroyed() || !tt.HasText(b.Items[0].Subject) {
		t.Fatal("closing the reply window must leave the selected inbox message")
	}
	click("搜索已缓存邮件")
	tt.Type("499")
	if !tt.HasText(b.Items[499].Subject) || a.Chosen.Peek() != b.Key(b.Items[0]) {
		t.Fatal(tt.Texts())
	}
	var draft *composer
	a.openComposer = func(c *composer) { draft = c }
	tt.Key(ui.Ctrl, ui.KeyN)
	if draft == nil || draft.account.ID != "x" || len(draft.Labels) != 2 {
		t.Fatal("Ctrl+N must open a new-mail draft", draft)
	}
	if err := tt.Click("账号管理"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	st := h.lastTester()
	if !st.HasText("保存更改") || !st.HasText("独立发件身份") || !st.HasText("alias@example.net") || !st.HasText("imap.example.org:993") || !st.HasText("smtp.example.org:465") {
		t.Fatal(st.Texts())
	}
	capture(t, st, "account")
	if err := st.Click("添加发件身份"); err != nil {
		t.Fatal(err, st.Texts())
	}
	capture(t, st, "setup")
	if h.count() != 2 {
		t.Fatal("identity editing must stay inside the account-management window", h.count())
	}
	if !st.HasText("SMTP 服务器") || st.HasText("IMAP 服务器") || !st.HasText("保存发件身份") || st.HasText("保存更改") {
		t.Fatal(st.Texts())
	}
	if err := st.Click("取消"); err != nil {
		t.Fatal(err, st.Texts())
	}
	if !st.HasText("保存更改") || !tt.HasText(b.Items[0].Subject) {
		t.Fatal("cancelling identity editing disturbed the underlying windows")
	}
	checkClean(t, tt, st)
}

type fakeSecrets struct{ mc.SecretStore }

func (fakeSecrets) Get(string) (string, error) { return "test", nil }
func TestInboxThroughView(t *testing.T) {
	for _, action := range []string{"archive", "moveMenu", "contextMenu"} {
		t.Run(action, func(t *testing.T) { testInboxAction(t, action) })
	}
}

func testInboxAction(t *testing.T, action string) {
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
	if action == "contextMenu" {
		if _, err := u.Append("INBOX", strings.NewReader("From: second@example.org\r\nSubject: Second\r\n\r\nOther body"), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}})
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
	defer func() {
		a.stop()
		a.stopPrefetch()
		a.stopSync()
		a.stopQueue()
		a.disk.Close()
	}()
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
	if action == "contextMenu" {
		wait("已加载 2 封    ·    可离线阅读 2 封")
		if !slices.Contains(tt.Texts(), "2") {
			t.Fatal(tt.Texts())
		}
		if err := tt.Click("Project"); err != nil {
			t.Fatal(err)
		}
		wait("Local message")
		wait("标为未读")
		if !slices.Contains(tt.Texts(), "1") {
			t.Fatal(tt.Texts())
		}
		chosen := a.Chosen.Peek()
		tt.SetSystemMenus(true)
		second, ok := tt.Find("Second")
		if !ok {
			t.Fatal(tt.Texts())
		}
		tt.RightClickAt(second.Center())
		if err := tt.ChooseMenuItem("标为已读"); err != nil {
			t.Fatal(err, tt.Menu())
		}
		wait("待同步操作已完成")
		if a.Chosen.Peek() != chosen || !tt.HasText("Local message") || slices.Contains(tt.Texts(), "1") {
			t.Fatal("changed selection or stale unread count", tt.Texts())
		}
		items, err := a.client.List(t.Context(), a.Box.Peek().Account, "INBOX", 0, 2)
		if err != nil || len(items) != 2 || !items[0].Seen || !items[1].Seen {
			t.Fatal("wrong right-click target", err)
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
		return
	}
	wait("已加载 1 封    ·    可离线阅读 1 封")
	if item := a.Box.Peek().Items[0]; item.Preview != "Local message" || item.HasAttachments {
		t.Fatalf("prefetched preview metadata missing: %+v", item)
	}
	if !tt.HasText("Local message") {
		t.Fatal("cached preview is not shown in the list", tt.Texts())
	}
	if !slices.Contains(tt.Texts(), "1") {
		t.Fatal("missing server unread count", a.Box.Peek().Folders)
	}
	if a.Box.Peek().Items[0].Seen {
		t.Fatal("prefetch marked message read")
	}
	original := a.Box.Peek()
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
	if action == "moveMenu" {
		tt.SetSystemMenus(true)
		if err := tt.Click("移动到"); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem("归档"); err != nil {
			t.Fatal(err)
		}
	} else if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err)
	}
	wait("选择一封邮件")
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("已加载 1 封    ·    可离线阅读 1 封")
	waitUI(t, tt, "queued operation settles", func() bool {
		return a.QueuePending.Peek() == 0 && a.QueueFailed.Peek() == 0
	})
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	// Close both server and database, then start a fresh UI with no network.
	a.stop()
	a.stopPrefetch()
	a.stopSync()
	a.stopQueue()
	srv.Close()
	if err = a.disk.Close(); err != nil {
		t.Fatal(err)
	}
	a = newApp(a.store, *a.Config.Peek())
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	tt = ui.NewTester(a.start, 1200, 750)
	if !tt.HasText("归档") {
		t.Fatal("cached folders missing from first frame", tt.Texts())
	}
	if tt.HasText("Project") {
		t.Fatal("moved mail resurrected")
	}
	if err = tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("已加载 1 封    ·    可离线阅读 1 封")
	wait("同步未完成")
	if err = tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
	wait("标为未读")
	wait("待同步 1 项")
	wait("同步未完成")
}

func TestIncrementalRefresh(t *testing.T) {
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
	for _, msg := range []string{
		"From: sender@example.org\r\nSubject: Project\r\nContent-Type: text/plain\r\n\r\nLocal message",
		"From: second@example.org\r\nSubject: Second\r\nContent-Type: text/plain\r\n\r\nOther body",
	} {
		if _, err := u.Append("INBOX", strings.NewReader(msg), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go srv.Serve(ln)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{{ID: "local", Name: "Local", Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}}})
	a.client.Roots = roots
	a.disk, err = mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		a.stop()
		a.stopPrefetch()
		a.stopSync()
		a.stopQueue()
		a.disk.Close()
	}()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "initial sync", func() bool { return tt.HasText("已加载 2 封    ·    可离线阅读 2 封") })
	waitUI(t, tt, "initial previews", func() bool { return tt.HasText("Local message") && tt.HasText("Other body") })

	// Another client adds a message, reads Project and moves Second away
	// while this window is open.
	ac := a.Box.Peek().Account
	items, err := a.client.List(t.Context(), ac, "INBOX", 0, 100)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	bySubject := map[string]mc.Summary{}
	for _, s := range items {
		bySubject[s.Subject] = s
	}
	if err = a.client.SetSeen(t.Context(), ac, "INBOX", bySubject["Project"], true); err != nil {
		t.Fatal(err)
	}
	if err = a.client.Move(t.Context(), ac, "INBOX", bySubject["Second"], "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Append("INBOX", strings.NewReader("From: fresh@example.org\r\nSubject: Fresh\r\nContent-Type: text/plain\r\n\r\nFresh body"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("刷新"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "incremental refresh", func() bool {
		b := a.Box.Peek()
		if len(b.Items) != 2 || b.Items[0].Subject != "Fresh" || b.Items[1].Subject != "Project" {
			return false
		}
		return b.Items[1].Seen && b.Items[1].Cached && b.Items[1].Preview == "Local message" && b.Items[0].Cached && b.Items[0].Preview == "Fresh body"
	})
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "cached body still opens", func() bool { return tt.HasText("Local message") })
	if !tt.HasText("已加载 2 封    ·    可离线阅读 2 封") {
		t.Fatal(tt.Texts())
	}
	checkClean(t, tt)
}

func TestQuickSetupDuplicate(t *testing.T) {
	// Only exercise the local duplicate check. No network should be necessary.
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{{ID: "existing", Email: "test@163.com", Name: "Test"}}})
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1080, 700)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	_, st := openAccountsWindow(t, tt, h)
	click(st, "添加邮箱")
	click(st, "邮件地址")
	st.Type("test@163.com")
	click(st, "密码 / 授权码")
	st.Type("synthetic")
	st.SetDark(true)
	capture(t, st, "quick-dark")
	click(st, "验证并添加")
	deadline := time.Now().Add(2 * time.Second)
	for a.Locked.Peek() && time.Now().Before(deadline) {
		runtime.Gosched()
		st.Frame()
	}
	waitUI(t, st, "duplicate failure appears in the inline editor", func() bool {
		return st.HasText("此邮箱已添加") || strings.Contains(a.Status.Peek(), "此邮箱已添加")
	})
	st.Frame()
	if !st.HasText("验证邮箱失败 · 此邮箱已添加，请在账号管理中编辑邮箱或添加发件身份") ||
		len(a.Config.Peek().Accounts) != 1 || a.NewAccountEditor == nil || !st.HasText("验证并添加") ||
		!st.HasText("test@163.com") {
		t.Fatal(st.Texts(), a.Status.Peek())
	}
	click(st, "取消")
	if a.NewAccountEditor != nil || h.count() != 1 || st.HasText("新邮箱") || !tt.HasText("test@163.com") {
		t.Fatal("cancel should discard only the draft and keep the mail view intact")
	}
	checkClean(t, tt, st)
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
	h := installTestWindows(t, a)
	defer a.stopSync()
	defer a.stop()
	tt := ui.NewTester(a.view, 1080, 700)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	fill := func(target *ui.Tester, label, value string) {
		t.Helper()
		click(target, label)
		target.Type(value)
	}
	waitUnlocked := func(target *ui.Tester) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for a.Locked.Peek() && time.Now().Before(until) {
			runtime.Gosched()
			target.Frame()
		}
		if a.Locked.Peek() {
			t.Fatal("save did not settle", target.Texts())
		}
	}
	addAccount := func(target *ui.Tester, email string) {
		t.Helper()
		click(target, "添加邮箱")
		click(target, "手动设置")
		fill(target, "邮件地址", email)
		fill(target, "IMAP 服务器", "127.0.0.1")
		fill(target, "SMTP 服务器", "127.0.0.1")
		fill(target, "收信密码", "read-code")
		fill(target, "发信密码", "send-code")
		click(target, "保存并添加")
		waitUnlocked(target)
		if a.NewAccountEditor != nil {
			t.Fatal("successful save must clear the new-account draft", target.Texts())
		}
	}
	click(tt, "添加邮箱")
	accountsWin := h.last()
	if accountsWin.spec.title != "Mailvell 账号管理" || accountsWin.spec.parent != h.main || accountsWin.spec.modal {
		t.Fatalf("first-run add must open the account window: %+v", accountsWin.spec)
	}
	stt := accountsWin.testerNow()
	addAccount(stt, "local@example.org")
	cfg, err := st.Load()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 0 || len(keys) != 2 {
		t.Fatal("incomplete account", err)
	}
	if a.Box.Peek().Account.ID == "" || !tt.HasText("local@example.org") {
		t.Fatal("first-run add must open the new account in the previous mail view", tt.Texts())
	}
	var draft *composer
	a.openComposer = func(c *composer) { draft = c }
	click(tt, "写邮件")
	if draft == nil || draft.account.ID != cfg.Accounts[0].ID || len(draft.Labels) != 1 || draft.Labels[0] != "local@example.org" {
		t.Fatal("new mail must open with the current account's sender", draft)
	}
	a.openComposer = a.showComposeWindow
	windowsBefore := h.count()
	click(stt, "添加发件身份")
	if h.count() != windowsBefore {
		t.Fatal("identity editing must stay inline in account management", h.count())
	}
	if !stt.HasText("邮箱账户") || !stt.HasText("保存发件身份") || stt.HasText("保存更改") {
		t.Fatal(stt.Texts())
	}
	fields := strings.Join(stt.Texts(), " ")
	if !stt.HasText("发件邮箱地址") || strings.Index(fields, "发件邮箱地址") >= strings.Index(fields, "显示名称") {
		t.Fatal("expected sender address before optional name", fields)
	}
	fill(stt, "SMTP 服务器", "relay.example.org")
	fill(stt, "发信密码", "additional")
	click(stt, "保存发件身份")
	if !stt.HasText("请填写发件邮箱地址") || a.Locked.Peek() || len(keys) != 2 {
		t.Fatal("missing sender address should block saving", stt.Texts())
	}
	fill(stt, "发件邮箱地址", "alias@example.org")
	click(stt, "保存发件身份")
	waitUnlocked(stt)
	stt.Frame()
	if h.count() != windowsBefore || a.ActiveIdentityEditor.Peek() != nil ||
		!stt.HasText("独立发件身份") || !stt.HasText("local@example.org") || a.SettingsID.Peek() != cfg.Accounts[0].ID {
		t.Fatal("saving identity should return to its account detail", stt.Texts())
	}
	cfg, err = st.Load()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 1 || len(keys) != 3 || cfg.Identities[0].AccountID != cfg.Accounts[0].ID {
		t.Fatal("extra sender not attached", err)
	}
	if cfg.Identities[0].Email != "alias@example.org" {
		t.Fatal("missing sender alias")
	}
	if !tt.HasText("local@example.org") || a.Box.Peek().Account.ID != cfg.Accounts[0].ID {
		t.Fatal("adding an identity must not perturb the main mail view")
	}
	addAccount(stt, "second@example.org")
	stt.Frame()
	if tt.HasText("添加发件身份") {
		t.Fatal("unexpected identity shortcut in inbox")
	}
	click(stt, "添加发件身份")
	if h.count() != windowsBefore {
		t.Fatal("second inline identity editor opened a window", h.count())
	}
	if !stt.HasText("second@example.org") || stt.HasText("邮件地址") {
		t.Fatal("identity editor must show only its read-only mailbox parent", stt.Texts())
	}
	fill(stt, "发件邮箱地址", "second@example.org")
	fill(stt, "SMTP 服务器", "other.example.org")
	fill(stt, "发信密码", "other")
	click(stt, "保存发件身份")
	waitUnlocked(stt)
	stt.Frame()
	cfg, err = st.Load()
	if err != nil || len(cfg.Identities) != 2 {
		t.Fatal("missing second identity", err)
	}
	sender := cfg.Identities[1]
	if sender.AccountID != cfg.Accounts[1].ID || sender.Email != "second@example.org" || sender.Outgoing.Username != sender.Email {
		t.Fatal("wrong mailbox or SMTP login", sender)
	}
	if a.Box.Peek().Account.ID != cfg.Accounts[0].ID {
		t.Fatal("adding the second account must keep the previous main account")
	}
	checkClean(t, tt, stt)
	accountsWin.Close()
	stt.Frame()
	if a.accountsOpen() {
		t.Fatal("account management window should close")
	}
}

func TestSettingsAccountContext(t *testing.T) {
	keys := testKeyring{}
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	newAccount := func(id, name, email string) mc.Account {
		return mc.Account{ID: id, Name: name, Email: email,
			Incoming: mc.Endpoint{Host: "imap." + id + ".example", Port: "993", Username: email, Security: "TLS"},
			Outgoing: mc.Endpoint{Host: "smtp." + id + ".example", Port: "465", Username: email, Security: "TLS"}}
	}
	main, side := newAccount("main", "主邮箱", "main@example.org"), newAccount("side", "副邮箱", "side@example.org")
	cfg := mc.Config{Accounts: []mc.Account{main, side}, Identities: []mc.Identity{
		{ID: "a-main", AccountID: main.ID, Email: "main-alias@example.net", Outgoing: mc.Endpoint{Host: "smtp-main-alias.example", Port: "465", Security: "TLS"}},
		{ID: "a-side", AccountID: side.ID, Name: "Side Alias", Email: "side-alias@example.net", Outgoing: mc.Endpoint{Host: "smtp-side-alias.example", Port: "587", Security: "STARTTLS"}},
	}}
	a := newApp(st, cfg)
	h := installTestWindows(t, a)
	b := &mailbox{Account: main, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}}}
	a.Box.Set(b)
	tt := ui.NewTester(a.view, 1200, 750)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	// The account menu opens account management for the account it belongs
	// to, even when that is not the account open in the inbox.
	openAccountMenu(t, tt, "side@example.org")
	if got := strings.Join(tt.Menu(), ","); got != "刷新邮箱,管理此账号" {
		t.Fatal(got)
	}
	if err := tt.ChooseMenuItem("管理此账号"); err != nil {
		t.Fatal(err)
	}
	stt := h.lastTester()
	accountsWin := h.last()
	if a.SettingsID.Peek() != side.ID || accountsWin.spec.title != "Mailvell 账号管理" ||
		accountsWin.spec.parent != h.main || accountsWin.spec.modal || accountsWin.spec.frameless != customTitleBar {
		t.Fatal(a.SettingsID.Peek(), accountsWin.spec.title, accountsWin.spec.parent, accountsWin.spec.modal)
	}
	if !stt.HasText("side-alias@example.net") || stt.HasText("main-alias@example.net") {
		t.Fatal(stt.Texts())
	}
	if !stt.HasText("imap.side.example:993") || !stt.HasText("smtp.side.example:465") {
		t.Fatal(stt.Texts())
	}
	capture(t, stt, "accounts")
	// Selecting another account shows only that account's identities.
	click(stt, "主邮箱")
	if a.SettingsID.Peek() != main.ID || !stt.HasText("main-alias@example.net") || stt.HasText("side-alias@example.net") {
		t.Fatal(stt.Texts())
	}
	if !stt.HasText("imap.main.example:993") || !stt.HasText("smtp.main.example:465") {
		t.Fatal(stt.Texts())
	}
	// Adding an identity happens in the right pane; cancelling discards the
	// draft and returns to the same account without creating a window.
	windowsBefore := h.count()
	click(stt, "添加发件身份")
	if h.count() != windowsBefore || !stt.HasText("main@example.org") || !stt.HasText("邮箱账户") ||
		!stt.HasText("保存发件身份") {
		t.Fatal(stt.Texts())
	}
	click(stt, "取消")
	if a.SettingsID.Peek() != main.ID || a.ActiveIdentityEditor.Peek() != nil ||
		h.count() != windowsBefore || !stt.HasText("保存更改") {
		t.Fatal(a.SettingsID.Peek(), stt.Texts())
	}
	// Account fields are edited directly in the right pane; server settings
	// stay collapsed until needed and Reset restores the saved values.
	if _, ok := stt.Find("编辑邮箱"); ok {
		t.Fatal("editing an account must not open a separate dialog")
	}
	if stt.HasText("IMAP 服务器") {
		t.Fatal("server fields should start collapsed")
	}
	click(stt, "收发服务器设置")
	stt.Frame()
	if !stt.HasText("IMAP 服务器") || !stt.HasText("SMTP 服务器") {
		t.Fatal(stt.Texts())
	}
	ed := a.AccountEditorFor(main)
	click(stt, "显示名称")
	stt.Key(ui.Cmd, ui.KeyA)
	stt.Type("临时名称")
	stt.Frame()
	if ed.Name.Peek() != "临时名称" {
		t.Fatal("inline field did not update the draft", ed.Name.Peek())
	}
	click(stt, "重置")
	stt.Frame()
	if ed.Name.Peek() != main.Name || a.Locked.Peek() || a.SettingsID.Peek() != main.ID {
		t.Fatal("reset did not restore the saved account", ed.Name.Peek(), main.Name)
	}
	// Saving an identity attaches it to the selected account only.
	click(stt, "副邮箱")
	click(stt, "添加发件身份")
	if h.count() != windowsBefore || !stt.HasText("side@example.org") {
		t.Fatal(stt.Texts())
	}
	click(stt, "发件邮箱地址")
	stt.Type("new-side@example.net")
	click(stt, "SMTP 服务器")
	stt.Type("smtp-new-side.example")
	click(stt, "发信密码")
	stt.Type("synthetic")
	click(stt, "保存发件身份")
	waitUI(t, stt, "inline identity saved", func() bool {
		return !a.Locked.Peek() && a.ActiveIdentityEditor.Peek() == nil
	}, tt)
	if a.SettingsID.Peek() != side.ID || h.count() != windowsBefore {
		t.Fatal(a.SettingsID.Peek(), stt.Texts())
	}
	next, err := st.Load()
	if err != nil || len(next.Accounts) != 2 || len(next.Identities) != 3 {
		t.Fatal("identity not saved", err, next)
	}
	added := next.Identities[2]
	if added.AccountID != side.ID || added.Email != "new-side@example.net" || added.Outgoing.Host != "smtp-new-side.example" {
		t.Fatal("identity attached to the wrong account", added)
	}
	if !stt.HasText("new-side@example.net") || !stt.HasText("side-alias@example.net") || stt.HasText("main-alias@example.net") {
		t.Fatal(stt.Texts())
	}
	// Editing an existing identity uses the same inline pane. A failed save
	// keeps its fields and error, and a successful save returns to the account.
	stt.Scroll(ui.Point{X: 760, Y: 520}, 0, 600)
	stt.Frame()
	click(stt, "编辑发件身份")
	if h.count() != windowsBefore || !stt.HasText("side-alias@example.net") ||
		stt.HasText("new-side@example.net") || !stt.HasText("保存发件身份") {
		t.Fatal(stt.Texts())
	}
	click(stt, "显示名称")
	stt.Key(ui.Cmd, ui.KeyA)
	stt.Type("更新后的身份")
	stt.Frame()
	click(stt, "保存发件身份")
	waitUI(t, stt, "identity password failure stays inline", func() bool {
		return !a.Locked.Peek() && stt.HasText("请填写 SMTP 密码或授权码")
	}, tt)
	if !stt.HasText("更新后的身份") || !stt.HasText("side-alias@example.net") {
		t.Fatal("failed identity save must retain all fields", stt.Texts())
	}
	unchanged, err := st.Load()
	if err != nil || unchanged.Identities[1].Name != "Side Alias" {
		t.Fatal("failed identity save changed stored data", err, unchanged.Identities)
	}
	// Switching accounts leaves the draft intact; returning to the identity
	// resumes the unsaved name instead of reloading the stored value.
	click(stt, "主邮箱")
	if a.SettingsID.Peek() != main.ID || a.ActiveIdentityEditor.Peek() != nil || !stt.HasText("保存更改") {
		t.Fatal("switching accounts should close only the active identity pane", stt.Texts())
	}
	click(stt, "副邮箱")
	stt.Scroll(ui.Point{X: 760, Y: 520}, 0, 600)
	stt.Frame()
	click(stt, "编辑发件身份")
	if !stt.HasText("更新后的身份") || !stt.HasText("保存发件身份") {
		t.Fatal("unsaved identity draft was not retained across account switching", stt.Texts())
	}
	click(stt, "发信密码")
	stt.Type("updated-secret")
	click(stt, "保存发件身份")
	waitUI(t, stt, "identity edit saved inline", func() bool {
		return !a.Locked.Peek() && a.ActiveIdentityEditor.Peek() == nil
	}, tt)
	if a.SettingsID.Peek() != side.ID || h.count() != windowsBefore ||
		!stt.HasText("保存更改") || !stt.HasText("更新后的身份") {
		t.Fatal(stt.Texts())
	}
	next, err = st.Load()
	if err != nil || len(next.Identities) != 3 || next.Identities[1].Name != "更新后的身份" ||
		next.Identities[1].Email != "side-alias@example.net" || next.Identities[1].AccountID != side.ID {
		t.Fatal("edited identity not stored", err, next.Identities)
	}
	if !tt.HasText("main@example.org") || tt.HasText("主邮箱") || a.Box.Peek().Account.ID != main.ID {
		t.Fatal("settings and identity editing must leave the main account unchanged")
	}
	accountsWin.Close()
	if !accountsWin.IsDestroyed() || a.accountsOpen() {
		t.Fatal("完成 should close the account management window")
	}
	checkClean(t, tt, stt)
}

func TestAccountMenuRefresh(t *testing.T) {
	first := mc.Account{ID: "a", Name: "甲邮箱", Email: "a@example.org"}
	second := mc.Account{ID: "b", Name: "乙邮箱", Email: "b@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{first, second}})
	defer a.stopSync()
	a.Box.Set(&mailbox{Account: first, Folder: "INBOX"})
	tt := ui.NewTester(a.view, 1080, 700)
	openAccountMenu(t, tt, "b@example.org")
	if err := tt.ChooseMenuItem("刷新邮箱"); err != nil {
		t.Fatal(err)
	}
	if a.Box.Peek().Account.ID != second.ID {
		t.Fatal("refresh should open the selected account", a.Box.Peek().Account.ID)
	}
	// The synthetic account has no server settings, so sync fails at
	// validation; the UI must not stay locked behind a stopped request.
	waitUI(t, tt, "refresh failure", func() bool {
		return !a.Locked.Peek() && strings.Contains(a.Status.Peek(), "同步失败")
	})
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func waitUI(t *testing.T, tt *ui.Tester, what string, cond func() bool, extra ...*ui.Tester) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for !cond() {
		if time.Now().After(until) {
			t.Fatal(what, tt.Texts())
		}
		runtime.Gosched()
		tt.Frame()
		for _, other := range extra {
			other.Frame()
		}
	}
}

func checkClean(t *testing.T, testers ...*ui.Tester) {
	t.Helper()
	for _, tt := range testers {
		if u, s := tt.Untracked(), tt.StaticEffects(); len(u)+len(s) > 0 {
			t.Fatal(u, s)
		}
	}
}

type sendCall struct {
	account  mc.Account
	identity mc.Identity
	draft    mc.Draft
}

func TestSenderLabels(t *testing.T) {
	senders := []mc.Identity{
		{Name: "工作", Email: "work@example.org", Outgoing: mc.Endpoint{Host: "smtp-a.example"}},
		{Name: "别名", Email: "work@example.org", Outgoing: mc.Endpoint{Host: "smtp-b.example"}},
		{Name: "另一个", Email: "other@example.org", Outgoing: mc.Endpoint{Host: "smtp-c.example"}},
	}
	want := []string{"工作 <work@example.org>  ·  smtp-a.example", "别名 <work@example.org>  ·  smtp-b.example", "另一个 <other@example.org>"}
	if labels := senderLabels(senders); !slices.Equal(labels, want) {
		t.Fatal(labels)
	}
	same := senderLabels([]mc.Identity{senders[0], senders[0]})
	if same[0] == same[1] || !strings.Contains(same[1], "（2）") {
		t.Fatal(same)
	}
}

func TestComposeWindow(t *testing.T) {
	ac := mc.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org", Outgoing: mc.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	alias := mc.Identity{ID: "alias", AccountID: "work", Name: "别名", Email: "alias@example.org", Outgoing: mc.Endpoint{Host: "smtp-alias.example", Port: "587", Security: "STARTTLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}, Identities: []mc.Identity{alias}})
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	ttMain := ui.NewTester(a.view, 1200, 750)
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := ttMain.Click("写邮件"); err != nil {
		t.Fatal(err, ttMain.Texts())
	}
	if opened == nil || opened.account.ID != ac.ID {
		t.Fatal("new-mail window did not open with the current account", opened)
	}
	if opened.Labels[0] != "工作邮箱 <work@example.org>" || opened.Labels[1] != "别名 <alias@example.org>" {
		t.Fatal(opened.Labels)
	}

	var mu sync.Mutex
	var calls []sendCall
	release := make(chan struct{})
	a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
		mu.Lock()
		calls = append(calls, sendCall{acc, i, d})
		mu.Unlock()
		<-release
		return "", nil, nil, nil
	}
	tt := ui.NewTester(opened.windowView, 880, 720)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	if !tt.HasExactText("发件人") || !tt.HasExactText("收件人") || !tt.HasExactText("主题") || !tt.HasExactText("正文") {
		t.Fatal(tt.Texts())
	}
	if tt.HasExactText("抄送") || tt.HasExactText("密送") {
		t.Fatal("cc and bcc should be collapsed by default", tt.Texts())
	}
	click("抄送/密送")
	if !tt.HasExactText("抄送") || !tt.HasExactText("密送") {
		t.Fatal("cc and bcc should expand", tt.Texts())
	}
	click("收起抄送/密送")
	if tt.HasExactText("抄送") || tt.HasExactText("密送") {
		t.Fatal("cc and bcc should collapse again", tt.Texts())
	}
	click("发件人")
	if err := tt.Click("别名 <alias@example.org>"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	click("收件人")
	tt.Type("friend@example.org")
	click("主题")
	tt.Type("周末计划")
	// The submit shortcut only sends from the body editor, not from other fields.
	tt.Key(ui.Cmd, ui.KeyEnter)
	if opened.Sending.Peek() {
		t.Fatal("submit shortcut outside the body must not send")
	}
	click("正文")
	tt.Type("你好，周末见。")
	capture(t, tt, "compose")
	// Repeated submission in the editor and on the button is ignored while
	// the first one runs.
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Key(ui.Cmd, ui.KeyEnter)
	if !opened.Sending.Peek() {
		t.Fatal("sending must be set synchronously")
	}
	_ = tt.Click("发送")
	close(release)
	waitUI(t, tt, "composer should close after acceptance", func() bool { return opened.Editor.Closed() })
	mu.Lock()
	if len(calls) != 1 {
		t.Fatal("duplicate submission", len(calls))
	}
	got := calls[0]
	mu.Unlock()
	if got.account.ID != ac.ID || got.identity.ID != alias.ID || got.draft.To != "friend@example.org" || got.draft.Subject != "周末计划" || !strings.Contains(got.draft.Body, "周末见") {
		t.Fatal("wrong delivery", got)
	}
	if a.Status.Peek() != "SMTP 已接受邮件" {
		t.Fatal(a.Status.Peek())
	}

	fresh := func(files []mc.Attachment) (*composer, *ui.Tester) {
		c := a.buildComposer(ac, []mc.Identity{ac.DefaultSender(), alias}, 0, "写邮件", mc.Draft{}, files, false, key{})
		return c, ui.NewTester(c.windowView, 880, 720)
	}
	// A clean draft closes without prompting.
	clean, tc := fresh(nil)
	cleanEvent := &mygo.CloseEvent{}
	clean.closeRequested(cleanEvent)
	if cleanEvent.DefaultPrevented() {
		t.Fatal("a clean draft must not block the window close event")
	}
	clean.requestClose()
	tc.Frame()
	if !clean.Editor.Closed() || tc.HasText("放弃未发送的邮件？") {
		t.Fatal("clean compose should close directly")
	}
	// A dirty draft asks, then keeps editing or discards as chosen.
	dirty, td := fresh(nil)
	if err := td.Click("正文"); err != nil {
		t.Fatal(err)
	}
	td.Type("还没写完")
	dirtyEvent := &mygo.CloseEvent{}
	dirty.closeRequested(dirtyEvent)
	if !dirtyEvent.DefaultPrevented() || !dirty.Confirming.Peek() {
		t.Fatal("the window close event must be blocked for unsent changes")
	}
	dirty.Confirming.Set(false)
	dirty.requestClose()
	td.Frame()
	if dirty.Editor.Closed() || !td.HasText("放弃未发送的邮件？") {
		t.Fatal("dirty compose must ask before closing", td.Texts())
	}
	capture(t, td, "discard")
	if err := td.Click("继续编辑"); err != nil {
		t.Fatal(err, td.Texts())
	}
	if dirty.Editor.Closed() || td.HasText("放弃未发送的邮件？") || !strings.Contains(dirty.Body.Peek(), "还没写完") {
		t.Fatal("keeping the draft lost its content", td.Texts())
	}
	dirty.requestClose()
	td.Frame()
	if err := td.Click("放弃并关闭"); err != nil {
		t.Fatal(err, td.Texts())
	}
	if !dirty.Editor.Closed() {
		t.Fatal("discarding must close the window")
	}
	// A failed submission keeps the fields, attachments and a real cause.
	a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
		return "", nil, nil, errors.New("smtp refused")
	}
	failed, tf := fresh([]mc.Attachment{{Name: "report.pdf", Data: []byte("data")}})
	clickF := func(label string) {
		t.Helper()
		if err := tf.Click(label); err != nil {
			t.Fatal(err, tf.Texts())
		}
	}
	clickF("收件人")
	tf.Type("friend@example.org")
	clickF("主题")
	tf.Type("报告")
	clickF("正文")
	tf.Type("请查收附件")
	clickF("发送")
	waitUI(t, tf, "send failure should be shown", func() bool { return tf.HasText("发送失败 · smtp refused") })
	if failed.Editor.Closed() || failed.Sending.Peek() || failed.To.Peek() != "friend@example.org" || failed.Subject.Peek() != "报告" || !strings.Contains(failed.Body.Peek(), "请查收附件") || len(*failed.Attachments.Peek()) != 1 {
		t.Fatal("failure must retain the draft and attachments")
	}
	if !tf.HasText("report.pdf") {
		t.Fatal(tf.Texts())
	}
	// SMTP acceptance with a failed archive closes the window and leaves
	// a retryable copy and notice in the main window.
	a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
		return "", []byte("raw-message"), errors.New("已发送文件夹不可用"), nil
	}
	archive, ta := fresh(nil)
	if err := ta.Click("收件人"); err != nil {
		t.Fatal(err)
	}
	ta.Type("friend@example.org")
	if err := ta.Click("发送"); err != nil {
		t.Fatal(err, ta.Texts())
	}
	waitUI(t, ta, "accepted mail should close the compose window", func() bool { return archive.Editor.Closed() })
	job := a.outbox.Pending()
	if !a.Pending.Peek() || job == nil || job.Raw == nil || !strings.Contains(a.Status.Peek(), "已发送文件夹不可用") {
		t.Fatal("archive failure must leave a retryable copy", job, a.Status.Peek())
	}
	ttMain.Frame()
	if !ttMain.HasText("已发送，归档待确认") || !ttMain.HasText("仅重试归档") {
		t.Fatal(ttMain.Texts())
	}
	checkClean(t, ttMain, tt, tc, td, tf, ta)
}

func TestForwardOpensWindow(t *testing.T) {
	a, tt, _, _, _, _ := inlineReplyFixture(t)
	b := *a.Box.Peek()
	a.Message.Set(&mc.Message{Summary: b.Items[0], Body: "原始正文内容", Attachments: []mc.Attachment{{Name: "plan.pdf", Data: []byte("pdf")}}})
	tt.Frame()
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := tt.Click("转发"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if opened == nil || opened.Inline || opened.Mode != "转发" || opened.Subject.Peek() != "Fwd: 季度计划" {
		t.Fatal("forward should open its own window", opened)
	}
	if len(opened.initialFiles) != 1 || opened.initialFiles[0].Name != "plan.pdf" || len(*opened.Attachments.Peek()) != 1 {
		t.Fatal("forward lost its attachments", opened.initialFiles)
	}
	if tt.HasText("放弃未发送的邮件？") {
		t.Fatal("forward must not replace the reading view")
	}
	checkClean(t, tt)
}

func TestComposeKeepsAccountAcrossInboxSwitch(t *testing.T) {
	acA := mc.Account{ID: "a", Name: "甲邮箱", Email: "a@example.org", Outgoing: mc.Endpoint{Host: "smtp-a.example", Port: "465", Security: "TLS"}}
	acB := mc.Account{ID: "b", Name: "乙邮箱", Email: "b@example.org", Outgoing: mc.Endpoint{Host: "smtp-b.example", Port: "465", Security: "TLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{acA, acB}, Identities: []mc.Identity{
		{ID: "alias-a", AccountID: "a", Name: "甲别名", Email: "alias-a@example.org", Outgoing: mc.Endpoint{Host: "smtp-alias-a.example", Port: "465", Security: "TLS"}},
		{ID: "alias-b", AccountID: "b", Name: "乙别名", Email: "alias-b@example.org", Outgoing: mc.Endpoint{Host: "smtp-alias-b.example", Port: "465", Security: "TLS"}},
	}})
	a.Box.Set(&mailbox{Account: acA, Folder: "INBOX"})
	tt := ui.NewTester(a.view, 1200, 750)
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := tt.Click("写邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if opened == nil || opened.account.ID != acA.ID {
		t.Fatal("new mail must start from the inbox's account", opened)
	}
	// Browsing another mailbox in the main window must not touch the draft.
	if err := tt.Click("b@example.org"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "main inbox should switch to the other account", func() bool { return a.Box.Peek().Account.ID == acB.ID })
	waitUI(t, tt, "failed sync should settle", func() bool { return !a.Locked.Peek() })
	if opened.account.ID != acA.ID {
		t.Fatal("draft account changed with the inbox", opened.account)
	}
	if len(opened.Labels) != 2 || !strings.Contains(opened.Labels[0], "甲邮箱") || !strings.Contains(opened.Labels[1], "甲别名") {
		t.Fatal("draft senders changed with the inbox", opened.Labels)
	}
	var mu sync.Mutex
	var got sendCall
	a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
		mu.Lock()
		got = sendCall{acc, i, d}
		mu.Unlock()
		return "", nil, nil, nil
	}
	ct := ui.NewTester(opened.windowView, 880, 720)
	if err := ct.Click("发件人"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	if err := ct.Click("甲别名 <alias-a@example.org>"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	if err := ct.Click("收件人"); err != nil {
		t.Fatal(err)
	}
	ct.Type("friend@example.org")
	if err := ct.Click("发送"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	waitUI(t, ct, "draft should send with its captured identity", func() bool { return opened.Editor.Closed() })
	mu.Lock()
	defer mu.Unlock()
	if got.account.ID != acA.ID || got.identity.ID != "alias-a" || got.identity.AccountID != acA.ID {
		t.Fatal("draft used the inbox's new account", got)
	}
	checkClean(t, tt, ct)
}

func inlineReplyFixture(t *testing.T) (*app, *ui.Tester, *testWindowHost, mc.Account, key, key) {
	t.Helper()
	ac := mc.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org", Outgoing: mc.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	cfg := mc.Config{Accounts: []mc.Account{ac}, Identities: []mc.Identity{
		{ID: "alias", AccountID: "work", Name: "别名", Email: "alias@example.org", Outgoing: mc.Endpoint{Host: "smtp-alias.example", Port: "587", Security: "STARTTLS"}},
	}}
	a := newApp(mc.Store{}, cfg)
	h := installTestWindows(t, a)
	first := mc.Summary{UID: 1, Validity: 1, MessageID: "m1", Subject: "季度计划", From: "June <june@example.org>", To: "work@example.org", Cc: "team@example.org", Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)}
	second := mc.Summary{UID: 2, Validity: 1, MessageID: "m2", Subject: "另一封邮件", From: "July <july@example.org>", To: "work@example.org", Date: time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)}
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}}, Items: []mc.Summary{first, second}}
	a.Box.Set(b)
	a.Chosen.Set(b.Key(first))
	a.Message.Set(&mc.Message{Summary: first, Body: "原始正文内容"})
	tt := ui.NewTester(a.view, 1200, 750)
	return a, tt, h, ac, b.Key(first), b.Key(second)
}

func openReplyForTest(t *testing.T, a *app, tt *ui.Tester, h *testWindowHost, label string) (*composer, *testNativeWindow, *ui.Tester) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if len(a.composers) == 0 {
		t.Fatalf("%s did not create a compose window", label)
	}
	w := h.last()
	c := a.composers[len(a.composers)-1]
	if c.win != w || w.spec.title != label || w.spec.modal || w.spec.parent != nil || w.spec.frameless != customTitleBar || w.spec.stateKey != "compose" {
		t.Fatalf("unexpected reply window: win=%v title=%q modal=%v parent=%v frameless=%v", c.win == w, w.spec.title, w.spec.modal, w.spec.parent, w.spec.frameless)
	}
	return c, w, w.testerNow()
}

func TestReplyWindow(t *testing.T) {
	t.Run("opens standalone windows with context and reply-all fields", func(t *testing.T) {
		a, tt, h, _, first, _ := inlineReplyFixture(t)
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		if c.Mode != "回复" || c.Inline || c.Target.UID != 0 {
			t.Fatal("reply must be a standalone composer", c.Mode, c.Inline, c.Target)
		}
		if !strings.Contains(c.To.Peek(), "june@example.org") || c.Subject.Peek() != "Re: 季度计划" || !strings.Contains(c.Body.Peek(), "原始正文内容") {
			t.Fatal(c.values())
		}
		if !ct.HasText("原始正文内容") || !ct.HasText("季度计划") || ct.HasText("放弃未发送的邮件？") {
			t.Fatal(ct.Texts())
		}
		if a.Chosen.Peek() != first || !tt.HasText("原始正文内容") {
			t.Fatal("reply must leave the reading view in place")
		}
		capture(t, ct, "reply-window")
		// The first window stays open while another reply-all window is
		// created; neither replaces the main view.
		click(tt, "全部回复")
		c2 := a.composers[len(a.composers)-1]
		w2 := h.last()
		ct2 := w2.testerNow()
		if c2 == c || w2 == w || c2.Mode != "全部回复" || !strings.Contains(c2.Cc.Peek(), "team@example.org") || !c2.CcOpen.Peek() {
			t.Fatal("reply-all did not open its own window", c2.Cc.Peek(), c2.CcOpen.Peek())
		}
		if !ct2.HasExactText("抄送") || !ct2.HasText("team@example.org") || !ct2.HasText("原始正文内容") {
			t.Fatal(ct2.Texts())
		}
		capture(t, ct2, "reply-all-window")
		if !w.IsDestroyed() && h.count() != 2 {
			t.Fatal("unexpected window count", h.count())
		}
		w.closeFromTitleBar(t, "关闭")
		if !w.IsDestroyed() || w2.IsDestroyed() {
			t.Fatal("clean reply window should close without prompting or closing the other window")
		}
		w2.closeFromTitleBar(t, "关闭")
		if !w2.IsDestroyed() {
			t.Fatal("second clean reply window should close")
		}
		if len(a.composers) != 0 || a.Chosen.Peek() != first || !tt.HasText("原始正文内容") {
			t.Fatal("closing reply windows disturbed the main view")
		}
		checkClean(t, tt, ct, ct2)
	})

	t.Run("dirty reply blocks only its own close", func(t *testing.T) {
		a, tt, h, _, _, second := inlineReplyFixture(t)
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		click(ct, "正文")
		ct.Type("我的补充")
		// Browsing another mail in the main window is not blocked and does
		// not touch the draft.
		click(tt, "另一封邮件")
		if a.Chosen.Peek() != second || w.IsDestroyed() || ct.HasText("放弃未发送的邮件？") ||
			!strings.Contains(c.Body.Peek(), "我的补充") {
			t.Fatalf("browsing must stay independent of the reply window: chosen=%v body=%q", a.Chosen.Peek() == second, c.Body.Peek())
		}
		// A native title-bar close of the dirty compose window is prevented.
		w.Close()
		if w.IsDestroyed() || !c.Confirming.Peek() {
			t.Fatal("dirty reply close was not intercepted")
		}
		ct.Frame()
		if !ct.HasText("放弃未发送的邮件？") {
			t.Fatal(ct.Texts())
		}
		click(ct, "继续编辑")
		if c.Confirming.Peek() || !strings.Contains(c.Body.Peek(), "我的补充") {
			t.Fatal("keeping the reply lost its content")
		}
		w.closeFromTitleBar(t, "关闭")
		ct.Frame()
		click(ct, "放弃并关闭")
		waitUI(t, tt, "discarding reply closes only its window", func() bool {
			return w.IsDestroyed() && len(a.composers) == 0 && c.Editor.Closed()
		})
		if a.Chosen.Peek() != second || tt.HasText("放弃未发送的邮件？") {
			t.Fatal("discarding the reply changed the main selection or prompted there")
		}
		checkClean(t, tt, ct)
	})

	t.Run("sends once and refuses close while sending", func(t *testing.T) {
		a, tt, h, ac, first, _ := inlineReplyFixture(t)
		var mu sync.Mutex
		var got []sendCall
		release := make(chan struct{})
		a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
			mu.Lock()
			got = append(got, sendCall{acc, i, d})
			mu.Unlock()
			<-release
			return "", nil, nil, nil
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		click(ct, "正文")
		ct.Type("我的回复内容")
		ct.Key(ui.Cmd, ui.KeyEnter)
		ct.Key(ui.Cmd, ui.KeyEnter)
		_ = ct.Click("发送")
		if !c.Sending.Peek() {
			t.Fatal("sending must be set synchronously")
		}
		waitUI(t, ct, "delivery should start", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(got) == 1
		})
		w.Close()
		if w.IsDestroyed() || c.Failure.Peek() != "正在发送邮件，请稍候" {
			t.Fatal("sending must block closing", w.IsDestroyed(), c.Failure.Peek())
		}
		ct.Frame()
		if !ct.HasText("正在发送邮件，请稍候") || !ct.HasText("我的回复内容") {
			t.Fatal(ct.Texts())
		}
		close(release)
		waitUI(t, ct, "reply closes after acceptance", func() bool {
			return w.IsDestroyed() && c.Editor.Closed() && len(a.composers) == 0
		})
		tt.Frame()
		mu.Lock()
		if len(got) != 1 {
			t.Fatal("duplicate submission", len(got))
		}
		call := got[0]
		mu.Unlock()
		d := call.draft
		if call.account.ID != ac.ID || call.identity.ID != ac.ID || d.To != "June <june@example.org>" || d.Subject != "Re: 季度计划" || d.InReplyTo != "m1" || !strings.Contains(d.Body, "我的回复内容") {
			t.Fatal("wrong reply", call)
		}
		if a.Status.Peek() != "SMTP 已接受邮件" || a.Chosen.Peek() != first || !tt.HasText("原始正文内容") || tt.HasText("我的回复内容") {
			t.Fatal(tt.Texts(), a.Status.Peek())
		}
		checkClean(t, tt, ct)
	})

	t.Run("failure keeps content in the window and retries", func(t *testing.T) {
		a, tt, h, _, first, _ := inlineReplyFixture(t)
		a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
			return "", nil, nil, errors.New("smtp refused")
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		if err := ct.Click("正文"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		ct.Type("保留我的回复")
		if err := ct.Click("发送"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, ct, "failure banner", func() bool { return ct.HasText("发送失败 · smtp refused") })
		if w.IsDestroyed() || c.Sending.Peek() || !strings.Contains(c.Body.Peek(), "保留我的回复") || !ct.HasText("保留我的回复") {
			t.Fatal("draft lost after failure", ct.Texts())
		}
		if a.Chosen.Peek() != first || !tt.HasText("原始正文内容") {
			t.Fatal("failure changed the main reading view")
		}
		a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
			return "", nil, nil, nil
		}
		if err := ct.Click("发送"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, tt, "reply closes after retry", func() bool {
			return w.IsDestroyed() && len(a.composers) == 0 && c.Editor.Closed()
		})
		checkClean(t, tt, ct)
	})
}
func TestListDensityAndPreview(t *testing.T) {
	ac := mc.Account{ID: "x", Name: "工作邮箱", Email: "work@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}}}
	for j := 0; j < 200; j++ {
		s := mc.Summary{UID: imap.UID(j + 1), Validity: 2, MessageID: fmt.Sprint(j), Subject: fmt.Sprintf("主体 %03d", j), From: "June <june@example.org>", To: "work@example.org", Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local), Seen: j%2 == 0}
		if j%2 == 0 {
			s.Preview = fmt.Sprintf("预览 %03d", j)
		}
		if j%3 == 0 {
			s.HasAttachments = true
		}
		if j%5 == 0 {
			s.Cached = true
		}
		b.Items = append(b.Items, s)
	}
	a.Box.Set(b)
	a.Chosen.Set(b.Key(b.Items[0]))
	a.Message.Set(&mc.Message{Summary: b.Items[0], Body: "正文内容"})
	tt := ui.NewTester(a.view, 1200, 750)
	if a.Density.Peek() != densityComfortable {
		t.Fatal("default density", a.Density.Peek())
	}
	if !tt.HasText("预览 000") || !slices.Contains(tt.Texts(), "含附件") || !slices.Contains(tt.Texts(), "可离线阅读") {
		t.Fatal("comfortable rows should show the cached preview and markers", tt.Texts())
	}
	capture(t, tt, "inbox-comfortable")
	inList := func(subject string) bool {
		r, ok := tt.Find(subject)
		return ok && r.X < 560 && r.X+r.W <= 565
	}
	tt.Scroll(ui.Point{X: 400, Y: 300}, 0, 360)
	tt.Frame()
	top := -1
	for j := range b.Items {
		if inList(b.Items[j].Subject) {
			top = j
			break
		}
	}
	if top <= 0 {
		t.Fatal("list did not scroll or rows stopped being virtual", top)
	}
	chosen := a.Chosen.Peek()
	// Compact rows hide the preview line but keep selection, the visible
	// range and the attachment marker.
	a.Density.Set(densityCompact)
	tt.Frame()
	tt.Frame()
	topCompact := -1
	for j := range b.Items {
		if inList(b.Items[j].Subject) {
			topCompact = j
			break
		}
	}
	if topCompact != top || a.Chosen.Peek() != chosen {
		t.Fatal("density switch moved the list or changed selection", top, topCompact, a.Chosen.Peek(), chosen)
	}
	if tt.HasText("预览 ") {
		t.Fatal("compact rows should not show previews", tt.Texts())
	}
	if !slices.Contains(tt.Texts(), "含附件") {
		t.Fatal("attachment marker missing in compact rows", tt.Texts())
	}
	capture(t, tt, "inbox-compact-density")
	// Comfortable rows restore the third line at the same place.
	a.Density.Set(densityComfortable)
	tt.Frame()
	tt.Frame()
	topBack := -1
	for j := range b.Items {
		if inList(b.Items[j].Subject) {
			topBack = j
			break
		}
	}
	if topBack != top || a.Chosen.Peek() != chosen {
		t.Fatal("density switch back moved the list or selection", top, topBack, a.Chosen.Peek(), chosen)
	}
	foundPreview := false
	for j := top; j < len(b.Items) && j < top+15; j++ {
		if j%2 == 0 && inList(b.Items[j].Subject) && tt.HasText(fmt.Sprintf("预览 %03d", j)) {
			foundPreview = true
		}
	}
	if !foundPreview {
		t.Fatal("comfortable rows lost their preview after switching", top, tt.Texts())
	}
	// Changing density in settings and returning keeps the chosen mail and
	// the visible range.
	settingsWin, st := openSettingsWindow(t, tt, h)
	settingsClick := func(label string) {
		t.Helper()
		if err := st.Click(label); err != nil {
			t.Fatal(err, st.Texts())
		}
	}
	settingsClick("阅读与外观")
	settingsClick("列表密度")
	settingsClick("紧凑（两行）")
	settingsWin.Close()
	tt.Frame()
	tt.Frame()
	topAfter := -1
	for j := range b.Items {
		if inList(b.Items[j].Subject) {
			topAfter = j
			break
		}
	}
	if topAfter != top || a.Chosen.Peek() != chosen || a.Density.Peek() != densityCompact {
		t.Fatal("density from settings lost the list position or selection", top, topAfter, a.Chosen.Peek(), chosen, a.Density.Peek())
	}
	a.TextSize.Set(textSizeLargest)
	tt.Frame()
	capture(t, tt, "inbox-large")
	tt.SetDark(true)
	capture(t, tt, "inbox-dark")
	checkClean(t, tt, st)
}

func TestPreferencesSettings(t *testing.T) {
	dir := t.TempDir()
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json")}
	ac := mc.Account{ID: "a", Name: "主邮箱", Email: "main@example.org"}
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	a := newApp(st, cfg)
	h := installTestWindows(t, a)
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	var applied []string
	a.applyTheme = func(v string) { applied = append(applied, v) }
	tt := ui.NewTester(a.view, 1200, 750)
	settingsWin, stt := openSettingsWindow(t, tt, h)
	settingsClick := func(label string) {
		t.Helper()
		if err := stt.Click(label); err != nil {
			t.Fatal(err, stt.Texts())
		}
	}
	settingsClick("阅读与外观")
	if !a.PrefsOpen.Peek() || !stt.HasText("列表密度") || !stt.HasText("字号") || !stt.HasText("主题") {
		t.Fatal(stt.Texts())
	}
	capture(t, stt, "settings-appearance")
	before, ok := stt.Find("列表密度")
	if !ok {
		t.Fatal(stt.Texts())
	}
	settingsClick("列表密度")
	settingsClick("紧凑（两行）")
	if a.Density.Peek() != densityCompact {
		t.Fatal("density preference", a.Density.Peek())
	}
	settingsClick("字号")
	settingsClick("较大")
	stt.Frame()
	if a.TextSize.Peek() != textSizeLarge {
		t.Fatal("text size preference", a.TextSize.Peek())
	}
	after, ok := stt.Find("列表密度")
	if !ok || after.H <= before.H {
		t.Fatal("heading did not follow the font size preference", before, after)
	}
	capture(t, stt, "settings-appearance-large")
	settingsClick("主题")
	settingsClick("深色")
	stt.Frame()
	if a.Appearance.Peek() != appearanceDark || len(applied) != 1 || applied[0] != appearanceDark {
		t.Fatal("appearance preference", a.Appearance.Peek(), applied)
	}
	// Account management lives in its own window and leaves these tabs open.
	accountsWin, accountsTester := openAccountsWindow(t, tt, h)
	if a.SettingsID.Peek() != ac.ID || !accountsTester.HasText("保存更改") || !accountsTester.HasText("main@example.org") {
		t.Fatal("account management did not open on the current account", accountsTester.Texts())
	}
	if settingsWin.IsDestroyed() || !a.settingsOpen() || !a.PrefsOpen.Peek() || !stt.HasText("列表密度") {
		t.Fatal("opening account management disturbed the settings window", stt.Texts())
	}
	settingsWin.Close()
	if !settingsWin.IsDestroyed() || a.settingsOpen() || accountsWin.IsDestroyed() || !a.accountsOpen() {
		t.Fatal("closing settings must leave account management open")
	}
	if err := a.saveLayout(); err != nil {
		t.Fatal(err)
	}
	reopened := newApp(st, cfg)
	if reopened.Density.Peek() != densityComfortable || reopened.Appearance.Peek() != appearanceSystem || reopened.TextSize.Peek() != textSizeStandard {
		t.Fatal("preference defaults changed")
	}
	reopened.loadLayout()
	if reopened.Density.Peek() != densityCompact || reopened.Appearance.Peek() != appearanceDark || reopened.TextSize.Peek() != textSizeLarge {
		t.Fatal("preferences were not restored", reopened.Density.Peek(), reopened.Appearance.Peek(), reopened.TextSize.Peek())
	}
	if view.ThemeSource(appearanceLight) != mygo.ThemeLight || view.ThemeSource(appearanceDark) != mygo.ThemeDark || view.ThemeSource(appearanceSystem) != mygo.ThemeSystem {
		t.Fatal("theme source mapping")
	}
	// Unknown stored values fall back to the defaults without losing widths.
	if err := os.WriteFile(filepath.Join(dir, "layout.json"), []byte(`{"Sidebar":200,"List":320,"Density":"未知","Appearance":"紫","TextSize":"巨"}`), 0600); err != nil {
		t.Fatal(err)
	}
	broken := newApp(st, cfg)
	broken.loadLayout()
	if broken.SideWidth.Peek() != 200 || broken.ListWidth.Peek() != 320 || broken.Density.Peek() != densityComfortable || broken.Appearance.Peek() != appearanceSystem || broken.TextSize.Peek() != textSizeStandard {
		t.Fatal("invalid preferences were accepted")
	}
	if !accountsTester.HasText("保存更改") || !accountsTester.HasText("main@example.org") {
		t.Fatal("account management window should still show the selected account")
	}
	checkClean(t, tt, stt, accountsTester)
}

func TestStartupFolderRefreshKeepsPendingInboxPage(t *testing.T) {
	ac := mc.Account{ID: "local", Email: "user@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	disk, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.disk = disk
	a.stopSync()
	a.syncs = nil
	defer closeOfflineApp(a)
	page := mailcache.Page{Items: []mc.Summary{{UID: 7, Validity: 3, Subject: "启动缓存邮件"}}}
	if err := disk.StorePage(t.Context(), ac, "INBOX", page, true); err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	var tt *ui.Tester
	a.newWindow = func(spec windowSpec) nativeWindow {
		tt = ui.NewTester(func() {
			spec.content()
			// Queue the directory refresh before the SQLite worker can post its page.
			ui.Current().Post(func() {
				a.applyFolders(ac, searchFolders())
			})
		}, float32(spec.width), float32(spec.height))
		return &testNativeWindow{}
	}
	a.openMainWindow()
	waitUI(t, tt, "cached inbox on startup", func() bool {
		return tt.HasText("启动缓存邮件") && len(a.Box.Peek().Folders) == len(searchFolders())
	})
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestRestartRestoresCachedPagesAcrossFolders(t *testing.T) {
	dir := t.TempDir()
	ac := mc.Account{ID: "local", Email: "user@example.org"}
	disk, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for folder, count := range map[string]int{"INBOX": 150, "Archive": 211} {
		for end := count; end > 0; end -= 100 {
			page := mailcache.Page{Folders: searchFolders(), More: end > 100 || folder == "Archive"}
			for i := end; i > max(0, end-100); i-- {
				page.Items = append(page.Items, mc.Summary{UID: imap.UID(i), Validity: 3, Subject: fmt.Sprintf("%s %d", folder, i)})
			}
			if err := disk.StorePage(t.Context(), ac, folder, page, end == count); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	a.stopSync()
	a.syncs = nil
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOfflineApp(a)
	a.restoreFolders()
	tt := ui.NewTester(a.start, 1200, 750)
	check := func(folder string, count int, more bool) {
		waitUI(t, tt, folder, func() bool {
			b := a.Box.Peek()
			return b.Folder == folder && len(b.Items) == count && b.Items[count-1].UID == 1 && b.More == more &&
				tt.HasText(fmt.Sprintf("已加载 %d 封    ·    可离线阅读 0 封", count))
		})
	}
	check("INBOX", 150, false)
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	check("Archive", 211, true)
	checkClean(t, tt)
}

func TestSidebarSettingsStayBelowScrollingFolders(t *testing.T) {
	ac := mc.Account{ID: "local", Email: "user@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	b := *a.Box.Peek()
	for i := 0; i < 60; i++ {
		b.Folders = append(b.Folders, mc.Folder{Name: fmt.Sprintf("Folder %02d", i), Selectable: true})
	}
	a.Box.Set(&b)
	tt := ui.NewTester(a.view, 1080, 700)
	defer tt.Close()
	before, ok := tt.Find("设置")
	if !ok {
		t.Fatal("missing settings")
	}
	manage, ok := tt.Find("账号管理")
	if !ok || manage.Y >= before.Y {
		t.Fatal("missing account management header", manage)
	}
	first, ok := tt.Find("Folder 00")
	if !ok {
		t.Fatal("missing folder")
	}
	tt.Scroll(ui.Point{X: 90, Y: 300}, 0, 500)
	tt.Frame()
	if r, ok := tt.Find("Folder 00"); ok && r.Y == first.Y {
		t.Fatal("folder list did not scroll")
	}
	if after, ok := tt.Find("账号管理"); !ok || after != manage || manage.Y >= first.Y {
		t.Fatal("account management must stay above folders", manage, after)
	}
	if after, ok := tt.Find("设置"); !ok || after != before {
		t.Fatal("settings moved", before, after)
	}
	checkClean(t, tt)
}
