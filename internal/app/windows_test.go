package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	view "github.com/weilence/mailvell/internal/ui"
)

type blockingSecrets struct {
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (s *blockingSecrets) Get(string) (string, error) { return "", errors.New("not found") }
func (s *blockingSecrets) Set(string, string) error {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return nil
}
func (s *blockingSecrets) Delete(string) error { return nil }

func TestSettingsWindowPreservesMainContextAndReopens(t *testing.T) {
	ac := account.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming: account.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing: account.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mail.Folder{{Name: "INBOX", Selectable: true}}}
	for j := 0; j < 160; j++ {
		b.Items = append(b.Items, mail.Summary{UID: mail.LocalID(j + 1), Validity: 3, MessageID: fmt.Sprintf("m%d", j),
			Subject: fmt.Sprintf("项目 %03d", j), From: "June <june@example.org>", To: ac.Email,
			Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)})
	}
	a.Box.Set(b)
	chosen := b.Key(b.Items[0])
	msg := mail.Message{Summary: b.Items[0], Body: "保留的阅读正文"}
	a.Chosen.Set(chosen)
	a.Message.Set(&msg)
	tt := ui.NewTester(a.view, 1200, 750)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	tt.Scroll(ui.Point{X: 400, Y: 300}, 0, 360)
	tt.Frame()
	listY := a.ListScroll.Y()
	if listY <= 0 {
		t.Fatal("list did not scroll")
	}

	// The first settings window is independent, non-modal and owned by main.
	sw1, st1 := openSettingsWindow(t, tt, h)
	if h.count() != 1 {
		t.Fatal("settings did not open exactly one window", h.count())
	}
	if sw1.spec.title != "Mailvell 设置" || sw1.spec.parent != h.main || sw1.spec.modal || sw1.spec.frameless != customTitleBar {
		t.Fatalf("settings window options wrong: title=%q parent-main=%v modal=%v frameless=%v",
			sw1.spec.title, sw1.spec.parent == h.main, sw1.spec.modal, sw1.spec.frameless)
	}
	if !st1.HasText("阅读与外观") || st1.HasText("账号管理") ||
		a.Chosen.Peek() != chosen || a.Message.Peek() == nil ||
		a.Box.Peek().Folder != "INBOX" || a.Box.Peek().Account.ID != ac.ID || a.ListScroll.Y() != listY {
		t.Fatal("opening settings changed the main mail context")
	}
	// Opening again focuses the existing window and does not reset its category.
	click(st1, "存储与缓存")
	st1.Frame()
	focusBefore := sw1.focusCount
	again, _ := openSettingsWindow(t, tt, h)
	if h.count() != 1 || sw1.focusCount != focusBefore+1 || !st1.HasText("存储与缓存") || a.StorageOpen.Peek() != true {
		t.Fatal("repeated settings open should focus the existing window in place")
	}
	if again != sw1 {
		t.Fatal("repeated settings open should not create another window")
	}
	sw1.closeFromTitleBar(t, "关闭窗口")
	if !sw1.IsDestroyed() || a.settingsOpen() {
		t.Fatal("完成 should close the settings window")
	}
	tt.Frame()
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.Box.Peek().Folder != "INBOX" ||
		a.Box.Peek().Account.ID != ac.ID || a.ListScroll.Y() != listY || a.Query.Peek() != "" || a.Search.Peek() != nil {
		t.Fatal("closing settings changed main selection, reader, folder or scroll")
	}

	// A native close behaves like 完成; reopening creates a fresh window.
	sw2, st2 := openSettingsWindow(t, tt, h)
	if h.count() != 2 {
		t.Fatal("settings did not reopen after close")
	}
	if sw2 == sw1 || a.settingsOpen() != true {
		t.Fatal("reopen reused a destroyed window")
	}
	sw2.Close()
	if !sw2.IsDestroyed() || a.settingsOpen() {
		t.Fatal("native settings close was not cleaned up")
	}
	tt.Frame()
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.ListScroll.Y() != listY {
		t.Fatal("native settings close changed main context")
	}

	// Search results, query and search scroll context survive another open/close.
	results := append([]mail.Summary(nil), b.Items...)
	a.Query.Set("项目")
	a.Search.Set(&searchView{Query: "项目", Items: results, Total: len(results), Cached: len(results)})
	tt.Frame()
	tt.Scroll(ui.Point{X: 400, Y: 300}, 0, 420)
	tt.Frame()
	searchY := a.SearchScroll.Y()
	if searchY <= 0 || a.Search.Peek() == nil {
		t.Fatal("search results did not scroll")
	}
	searchPtr := a.Search.Peek()
	sw3, st3 := openSettingsWindow(t, tt, h)
	if h.count() != 3 {
		t.Fatal("settings did not reopen for the search context check")
	}
	again, _ = openSettingsWindow(t, tt, h)
	if h.count() != 3 || sw3.focusCount == 0 {
		t.Fatal("repeated open on the search view created a duplicate settings window")
	}
	if again != sw3 {
		t.Fatal("search-view open did not focus the existing settings window")
	}
	sw3.closeFromTitleBar(t, "关闭窗口")
	tt.Frame()
	if a.Search.Peek() != searchPtr || a.Query.Peek() != "项目" || a.SearchScroll.Y() != searchY ||
		a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.ListScroll.Y() != listY {
		t.Fatal("search selection, query or scroll changed after settings closed")
	}
	checkClean(t, tt, st1, st2, st3)
}

func TestSettingsMenuOpensSeparateWindows(t *testing.T) {
	ac := account.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	h := installTestWindows(t, a)
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: []mail.Folder{{Name: "INBOX", Selectable: true}}})
	tt := ui.NewTester(a.view, 1200, 750)

	settingsWin, settingsTester := openSettingsWindow(t, tt, h)
	if settingsWin.spec.title != "Mailvell 设置" || a.accountsOpen() {
		t.Fatal(settingsWin.spec.title, a.accountsOpen())
	}
	if !settingsTester.HasText("阅读与外观") || !settingsTester.HasText("存储与缓存") ||
		!settingsTester.HasText("同步与自动保存") || settingsTester.HasText("添加邮箱") ||
		settingsTester.HasText("保存更改") {
		t.Fatal(settingsTester.Texts())
	}

	accountsWin, accountsTester := openAccountsWindow(t, tt, h)
	if accountsWin == settingsWin || h.count() != 2 || !a.settingsOpen() || !a.accountsOpen() ||
		settingsWin.IsDestroyed() || settingsWin.spec.frameless != customTitleBar || accountsWin.spec.frameless != customTitleBar ||
		accountsWin.spec.title != "Mailvell 账号管理" {
		t.Fatal(h.count(), a.settingsOpen(), a.accountsOpen(), settingsWin.IsDestroyed(), accountsWin.spec.title)
	}
	for _, tester := range []*ui.Tester{settingsTester, accountsTester} {
		if _, ok := tester.Find("完成"); ok {
			t.Fatal("settings and account windows must not keep the Done button", tester.Texts())
		}
	}
	if !accountsTester.HasText("保存更改") || !accountsTester.HasText(ac.Email) ||
		accountsTester.HasText("存储与缓存") || accountsTester.HasText("同步与自动保存") {
		t.Fatal(accountsTester.Texts())
	}
	for name, tester := range map[string]*ui.Tester{"main": tt, "settings": settingsTester, "accounts": accountsTester} {
		if _, ok := tester.AccessByRole(ui.RoleImage, "Mailvell 图标"); ok != customTitleBar {
			t.Fatalf("%s unexpected title bar icon visibility", name)
		}
	}
	if customTitleBar && (!settingsTester.HasText("设置") || !accountsTester.HasText("账号管理")) {
		t.Fatal("auxiliary title bars should show their window title", settingsTester.Texts(), accountsTester.Texts())
	}

	// Repeated opens focus each window in place and keep its current content.
	if err := settingsTester.Click("存储与缓存"); err != nil {
		t.Fatal(err, settingsTester.Texts())
	}
	settingsTester.Frame()
	focusSettings, focusAccounts := settingsWin.focusCount, accountsWin.focusCount
	againSettings, againSettingsTester := openSettingsWindow(t, tt, h)
	againAccounts, againAccountsTester := openAccountsWindow(t, tt, h)
	if h.count() != 2 || againSettings != settingsWin || againAccounts != accountsWin ||
		againSettingsTester != settingsTester || againAccountsTester != accountsTester {
		t.Fatal("repeated opens duplicated a window", h.count())
	}
	if settingsWin.focusCount != focusSettings+1 || accountsWin.focusCount != focusAccounts+1 {
		t.Fatal("repeated opens did not focus each existing window", settingsWin.focusCount, focusSettings, accountsWin.focusCount, focusAccounts)
	}
	if !a.StorageOpen.Peek() || a.PrefsOpen.Peek() || !againSettingsTester.HasText("每个邮箱单独设置自动离线范围") ||
		a.SettingsID.Peek() != ac.ID || !againAccountsTester.HasText("保存更改") {
		t.Fatal("repeated opens reset the current category or account", a.StorageOpen.Peek(), againSettingsTester.Texts(), a.SettingsID.Peek(), againAccountsTester.Texts())
	}

	settingsWin.closeFromTitleBar(t, "关闭窗口")
	settingsTester.Frame()
	if !settingsWin.IsDestroyed() || a.settingsOpen() || accountsWin.IsDestroyed() || !a.accountsOpen() {
		t.Fatal("closing settings must leave account management open")
	}
	accountsWin.closeFromTitleBar(t, "关闭窗口")
	accountsTester.Frame()
	if !accountsWin.IsDestroyed() || a.accountsOpen() || a.Box.Peek().Account.ID != ac.ID {
		t.Fatal("closing account management must return to the unchanged main window")
	}
	checkClean(t, tt, settingsTester, accountsTester)
}

func TestInlineAccountDraftValidationAndFirstRun(t *testing.T) {
	keys := testKeyring{}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	a := newApp(st, mc.Config{})
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1100, 720)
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
	click(tt, "添加邮箱")
	if h.count() != 1 {
		t.Fatal("first-run add did not open the account window", h.count())
	}
	accountsWin := h.last()
	if accountsWin.spec.parent != h.main || accountsWin.spec.modal || accountsWin.spec.title != "Mailvell 账号管理" {
		t.Fatalf("first-run account window options wrong: title=%q parent-main=%v modal=%v",
			accountsWin.spec.title, accountsWin.spec.parent == h.main, accountsWin.spec.modal)
	}
	dt := accountsWin.testerNow()
	if !tt.HasText("欢迎使用 Mailvell") || a.NewAccountEditor == nil || a.SettingsID.Peek() != view.NewAccountID {
		t.Fatal("first-run draft did not keep the main view or select a draft", tt.Texts())
	}
	if _, ok := dt.Find("新邮箱"); !ok || !dt.HasText("验证并添加") {
		t.Fatal("new draft should appear on the left and in the editor", dt.Texts())
	}
	// Another open request focuses the existing window and keeps one draft.
	before, draft := accountsWin.focusCount, a.NewAccountEditor
	a.newAccount()
	if h.count() != 1 || accountsWin.focusCount != before+1 || a.NewAccountEditor != draft ||
		a.SettingsID.Peek() != view.NewAccountID {
		t.Fatal("repeated add request duplicated the draft or failed to focus the account window")
	}
	// A failed manual save keeps every field and explains the cause inline.
	click(dt, "手动设置")
	fill(dt, "邮件地址", "retained@example.org")
	click(dt, "保存并添加")
	waitUI(t, dt, "manual save failure reported inline", func() bool {
		return !a.Locked.Peek() && dt.HasText("保存账号失败 · ")
	})
	if len(a.Config.Peek().Accounts) != 0 || a.NewAccountEditor == nil ||
		!dt.HasText("retained@example.org") || !dt.HasText("IMAP 服务器") || !dt.HasText("保存并添加") {
		t.Fatal("failed account save lost input or replaced the draft", dt.Texts())
	}
	click(dt, "取消")
	if a.NewAccountEditor != nil || accountsWin.IsDestroyed() || !dt.HasText("还没有邮箱账户") {
		t.Fatal("cancel should discard only the draft and keep the account window")
	}

	// A valid manual save clears the draft and opens the first account in
	// the same main mail view.
	click(dt, "添加邮箱")
	click(dt, "手动设置")
	fill(dt, "邮件地址", "first@example.org")
	fill(dt, "IMAP 服务器", "127.0.0.1")
	fill(dt, "SMTP 服务器", "127.0.0.1")
	fill(dt, "收信密码", "read-code")
	fill(dt, "发信密码", "send-code")
	click(dt, "保存并添加")
	waitUI(t, dt, "first account saved inline", func() bool {
		return !a.Locked.Peek() && a.NewAccountEditor == nil &&
			a.Box.Peek().Account.Email == "first@example.org" && len(a.Config.Peek().Accounts) == 1
	}, tt)
	if a.Box.Peek().Account.ID == "" || len(a.Config.Peek().Accounts) != 1 || len(keys) != 2 ||
		accountsWin.IsDestroyed() || !dt.HasText("独立发件身份") || dt.HasText("验证并添加") {
		t.Fatal("first-run success did not return to the mail view", dt.Texts())
	}
	checkClean(t, tt, dt)
}
func TestInlineAccountEditKeepsMainContextAndDoesNotDuplicate(t *testing.T) {
	dir := t.TempDir()
	keys := testKeyring{}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: keys}
	off := 30
	ac := account.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming:    account.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing:    account.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"},
		OfflineDays: &off, CacheLimit: 2 << 30}
	cfg := mc.Config{Accounts: []account.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "Archive", Folders: []mail.Folder{{Name: "Archive", Selectable: true}}}
	for j := 0; j < 120; j++ {
		b.Items = append(b.Items, mail.Summary{UID: mail.LocalID(j + 1), Validity: 5, MessageID: fmt.Sprintf("e%d", j),
			Subject: fmt.Sprintf("保留邮件 %03d", j), From: "June <june@example.org>", To: ac.Email,
			Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)})
	}
	a.Box.Set(b)
	chosen := b.Key(b.Items[2])
	msg := mail.Message{Summary: b.Items[2], Body: "编辑账户期间的阅读正文"}
	a.Chosen.Set(chosen)
	a.Message.Set(&msg)
	a.Query.Set("保留")
	search := &searchView{Query: "保留", Items: append([]mail.Summary(nil), b.Items...), Total: len(b.Items), Cached: len(b.Items)}
	a.Search.Set(search)
	tt := ui.NewTester(a.view, 1200, 750)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	tt.Frame()
	tt.Scroll(ui.Point{X: 400, Y: 300}, 0, 300)
	tt.Frame()
	scrollY := a.SearchScroll.Y()
	if scrollY <= 0 {
		t.Fatal("search list did not scroll before edit")
	}
	accountsWin, stt := openAccountsWindow(t, tt, h)
	if _, ok := stt.Find("编辑邮箱"); ok || !stt.HasText("保存更改") || !stt.HasText("显示名称") {
		t.Fatal("account should be edited directly in the right pane", stt.Texts())
	}
	if stt.HasText("IMAP 服务器") {
		t.Fatal("server settings should start collapsed")
	}
	click(stt, "显示名称")
	stt.Key(ui.Cmd, ui.KeyA)
	stt.Type("新名字")
	click(stt, "保存更改")
	waitUI(t, stt, "inline account edit saved", func() bool {
		return !a.Locked.Peek() && a.Config.Peek().Accounts[0].Name == "新名字"
	}, tt)
	tt.Frame()
	stt.Frame()
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Accounts) != 1 || loaded.Accounts[0].Name != "新名字" ||
		loaded.Accounts[0].OfflineWindow() != 30 || loaded.Accounts[0].CacheLimit != 2<<30 {
		t.Fatalf("account edit lost fields or cache settings: %+v", loaded.Accounts)
	}
	if accountsWin.IsDestroyed() || !stt.HasText("新名字") || !a.accountsOpen() || h.count() != 1 {
		t.Fatal("account management should remain open on the edited account", h.count())
	}
	if a.Search.Peek() != search || a.Query.Peek() != "保留" || a.Chosen.Peek() != chosen ||
		a.Message.Peek() == nil || a.Message.Peek().Body != msg.Body || a.Box.Peek().Folder != "Archive" ||
		a.Box.Peek().Account.Name != "新名字" || a.SearchScroll.Y() != scrollY {
		t.Fatal("same-scope account edit disturbed main selection, search or scroll")
	}
	if len(keys) != 0 {
		t.Fatal("blank passwords on edit wrote credentials", keys)
	}
	accountsWin.closeFromTitleBar(t, "关闭窗口")
	if !accountsWin.IsDestroyed() || a.accountsOpen() {
		t.Fatal("account management did not close")
	}
	tt.Frame()
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.Search.Peek() != search || a.SearchScroll.Y() != scrollY {
		t.Fatal("closing account management after edit disturbed main context")
	}
	checkClean(t, tt, stt)
}
func TestComposeForcedCloseProcessesLateResultOnce(t *testing.T) {
	dir := t.TempDir()
	cfg, _, _ := draftTestConfig()
	a, disk := openDraftTestApp(t, dir, cfg)
	defer disk.Close()
	defer a.stopDrafts()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1200, 750)
	if err := main.Click("写邮件"); err != nil {
		t.Fatal(err, main.Texts())
	}
	w := h.last()
	ct := w.testerNow()
	if len(a.composers) != 1 {
		t.Fatal("compose window was not recorded")
	}
	c := a.composers[0]
	if c.win != w || w.spec.modal || w.spec.parent != nil || w.spec.frameless != customTitleBar {
		t.Fatal("compose window must be independent and non-modal")
	}
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	fill := func(label, value string) {
		t.Helper()
		click(ct, label)
		ct.Type(value)
	}
	fill("收件人", "friend@example.org")
	fill("主题", "强制关闭时的发送")
	fill("正文", "迟到的结果仍需处理")
	advanceDraftSave(ct)
	waitUI(t, ct, "draft saved before send", func() bool {
		saved, err := disk.Drafts(context.Background(), "")
		return err == nil && len(saved) == 1
	})
	var mu sync.Mutex
	calls := 0
	release := make(chan struct{})
	a.deliverMail = func(ctx context.Context, acc account.Account, i account.Identity, d mail.Draft) (string, []byte, error, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		<-release
		return "late-id", []byte("raw"), nil, nil
	}
	click(ct, "发送")
	waitUI(t, ct, "delivery started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls == 1
	})
	// Force the window away beneath the running send, bypassing OnClose. The
	// pending delivery must still be processed once and must not touch the
	// detached window's UI.
	w.destroy()
	if !w.IsDestroyed() || !c.closed || c.win != w || len(a.composers) != 0 || !c.Editor.Closed() {
		t.Fatal("forced close did not release the composer or window")
	}
	close(release)
	waitUI(t, main, "late send result handled through the main window", func() bool {
		return a.Status.Peek() == "SMTP 已接受邮件"
	})
	waitUI(t, main, "late success deletes the local draft", func() bool {
		saved, err := disk.Drafts(context.Background(), "")
		return err == nil && len(saved) == 0
	})
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("late result was delivered %d times", calls)
	}
	checkClean(t, main, ct)
}

func TestInlineAccountSaveCompletesAfterOwnerAndMainCloseWithComposeOpen(t *testing.T) {
	cfg, ac, _ := draftTestConfig()
	secrets := &blockingSecrets{release: make(chan struct{}), started: make(chan struct{})}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1200, 750)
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
	click(main, "写邮件")
	composeWin := h.last()
	ct := composeWin.testerNow()
	if len(a.composers) != 1 || a.composers[0].Context == nil {
		t.Fatal("compose window content was not built")
	}
	compose := a.composers[0]
	accountsWin, stt := openAccountsWindow(t, main, h)
	click(stt, "添加邮箱")
	click(stt, "手动设置")
	fill(stt, "邮件地址", "late@example.org")
	fill(stt, "IMAP 服务器", "127.0.0.1")
	fill(stt, "SMTP 服务器", "127.0.0.1")
	fill(stt, "收信密码", "read-code")
	fill(stt, "发信密码", "send-code")
	click(stt, "保存并添加")
	select {
	case <-secrets.started:
	case <-time.After(4 * time.Second):
		t.Fatal("inline account save never reached the credential store")
	}
	if !a.Locked.Peek() || accountsWin.IsDestroyed() || a.NewAccountEditor == nil {
		t.Fatal("draft should stay selected and locked while saving")
	}
	// Closing main destroys its owned account window. The independent compose
	// window remains and keeps a live UI context for the late save result.
	h.main.Close()
	if !h.main.IsDestroyed() || !accountsWin.IsDestroyed() || composeWin.IsDestroyed() ||
		a.accountsOpen() {
		t.Fatal("owner close did not tear down only the owned window chain")
	}
	close(secrets.release)
	waitUI(t, ct, "late inline account completion delivered through compose window", func() bool {
		return !a.Locked.Peek() && len(a.Config.Peek().Accounts) == 2 && a.NewAccountEditor == nil
	})
	loaded, err := st.Load()
	if err != nil || len(loaded.Accounts) != 2 || loaded.Accounts[1].Email != "late@example.org" {
		t.Fatalf("completed account save was not persisted: %+v %v", loaded.Accounts, err)
	}
	if a.SettingsID.Peek() != loaded.Accounts[1].ID {
		t.Fatal("late save did not select the saved account")
	}
	if a.Box.Peek().Account.ID != ac.ID {
		t.Fatal("closing the owner chain should keep the existing main account selection")
	}
	// The compose window is still usable after the late result.
	click(ct, "收件人")
	ct.Type("friend@example.org")
	if compose.closed || compose.To.Peek() != "friend@example.org" || !ct.HasText("收件人") {
		t.Fatal("compose window was disturbed by the account save")
	}
	composeWin.destroy()
	checkClean(t, ct)
}
