package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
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
	if !tt.HasText("抄送") || !tt.HasText("team@example.org") {
		t.Fatal(tt.Texts())
	}
	click("收起")
	tt.SetSystemMenus(true)
	click("邮件操作 " + b.Items[0].Subject)
	if !strings.Contains(strings.Join(tt.Menu(), ","), "移动到") {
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
