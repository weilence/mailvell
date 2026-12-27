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
	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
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
	ac := mc.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming: mc.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing: mc.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}}}
	for j := 0; j < 160; j++ {
		b.Items = append(b.Items, mc.Summary{UID: imap.UID(j + 1), Validity: 3, MessageID: fmt.Sprintf("m%d", j),
			Subject: fmt.Sprintf("项目 %03d", j), From: "June <june@example.org>", To: ac.Email,
			Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)})
	}
	a.Box.Set(b)
	chosen := b.Key(b.Items[0])
	msg := mc.Message{Summary: b.Items[0], Body: "保留的阅读正文"}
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
	click(tt, "设置")
	if h.count() != 1 {
		t.Fatal("settings did not open exactly one window", h.count())
	}
	sw1 := h.last()
	st1 := sw1.testerNow()
	if sw1.spec.title != "Mailvell 设置" || sw1.spec.parent != h.main || sw1.spec.modal || sw1.spec.frameless {
		t.Fatalf("settings window options wrong: title=%q parent-main=%v modal=%v frameless=%v",
			sw1.spec.title, sw1.spec.parent == h.main, sw1.spec.modal, sw1.spec.frameless)
	}
	if !st1.HasText("账户设置") || a.Chosen.Peek() != chosen || a.Message.Peek() == nil ||
		a.Box.Peek().Folder != "INBOX" || a.Box.Peek().Account.ID != ac.ID || a.ListScroll.Y() != listY {
		t.Fatal("opening settings changed the main mail context")
	}
	// Opening again focuses the existing window and does not reset its category.
	click(st1, "存储与缓存")
	st1.Frame()
	focusBefore := sw1.focusCount
	click(tt, "设置")
	if h.count() != 1 || sw1.focusCount != focusBefore+1 || !st1.HasText("存储与缓存") || a.StorageOpen.Peek() != true {
		t.Fatal("repeated settings open should focus the existing window in place")
	}
	click(st1, "完成")
	if !sw1.IsDestroyed() || a.settingsOpen() {
		t.Fatal("完成 should close the settings window")
	}
	tt.Frame()
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.Box.Peek().Folder != "INBOX" ||
		a.Box.Peek().Account.ID != ac.ID || a.ListScroll.Y() != listY || a.Query.Peek() != "" || a.Search.Peek() != nil {
		t.Fatal("closing settings changed main selection, reader, folder or scroll")
	}

	// A native close behaves like 完成; reopening creates a fresh window.
	click(tt, "设置")
	if h.count() != 2 {
		t.Fatal("settings did not reopen after close")
	}
	sw2 := h.last()
	st2 := sw2.testerNow()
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
	results := append([]mc.Summary(nil), b.Items...)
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
	click(tt, "设置")
	if h.count() != 3 {
		t.Fatal("settings did not reopen for the search context check")
	}
	sw3 := h.last()
	st3 := sw3.testerNow()
	click(tt, "设置")
	if h.count() != 3 || sw3.focusCount == 0 {
		t.Fatal("repeated open on the search view created a duplicate settings window")
	}
	click(st3, "完成")
	tt.Frame()
	if a.Search.Peek() != searchPtr || a.Query.Peek() != "项目" || a.SearchScroll.Y() != searchY ||
		a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.ListScroll.Y() != listY {
		t.Fatal("search selection, query or scroll changed after settings closed")
	}
	checkClean(t, tt, st1, st2, st3)
}

func TestAccountDialogModalOwnershipFailureAndFirstRun(t *testing.T) {
	keys := testKeyring{}
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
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
		t.Fatal("first-run add did not open a dialog", h.count())
	}
	d := h.last()
	if d.spec.parent != h.main || !d.spec.modal || d.spec.title != "添加邮箱" {
		t.Fatalf("first-run dialog must be modal to main: title=%q parent-main=%v modal=%v", d.spec.title, d.spec.parent == h.main, d.spec.modal)
	}
	dt := d.testerNow()
	if !tt.HasText("欢迎使用 Mailvell") {
		t.Fatal("first-run dialog replaced the main view")
	}
	// Another open request focuses the existing dialog, never duplicates it.
	before := d.focusCount
	a.openAddAccount(false)
	a.openAddAccount(true)
	if h.count() != 1 || d.focusCount != before+2 {
		t.Fatal("duplicate add-account dialog opened or existing dialog was not focused")
	}
	// A failed manual save keeps every field and explains the cause inside
	// the dialog instead of closing it or replacing the mail view.
	click(dt, "手动设置")
	fill(dt, "邮件地址", "retained@example.org")
	click(dt, "保存")
	waitUI(t, dt, "manual save failure reported in dialog", func() bool {
		return !a.Locked.Peek() && dt.HasText("保存失败 · ")
	})
	if d.IsDestroyed() || len(a.Config.Peek().Accounts) != 0 || !dt.HasText("retained@example.org") || !dt.HasText("IMAP 服务器") {
		t.Fatal("failed account save lost input or closed the dialog", dt.Texts())
	}
	// The dialog cannot disappear underneath an in-flight save. This models
	// the locked window while the background store call is running.
	a.Locked.Set(true)
	d.Close()
	dt.Frame()
	if d.IsDestroyed() || !dt.HasText("正在保存，请稍候后关闭") {
		t.Fatal("saving dialog allowed close or omitted the reason", dt.Texts())
	}
	a.Locked.Set(false)
	click(dt, "取消")
	if !d.IsDestroyed() || a.formOpen() || a.Locked.Peek() {
		t.Fatal("cancel should close only the dialog")
	}

	// A valid manual save closes the dialog and opens the first account in
	// the same main mail view.
	click(tt, "添加邮箱")
	d2 := h.last()
	dt2 := d2.testerNow()
	click(dt2, "手动设置")
	fill(dt2, "邮件地址", "first@example.org")
	fill(dt2, "IMAP 服务器", "127.0.0.1")
	fill(dt2, "SMTP 服务器", "127.0.0.1")
	fill(dt2, "收信密码", "read-code")
	fill(dt2, "发信密码", "send-code")
	click(dt2, "保存")
	waitUI(t, dt2, "first account saved and dialog closed", func() bool {
		return !a.Locked.Peek() && d2.IsDestroyed() && a.Box.Peek().Account.Email == "first@example.org"
	}, tt)
	if a.Box.Peek().Account.ID == "" || len(a.Config.Peek().Accounts) != 1 || len(keys) != 2 || tt.HasText("验证并添加") {
		t.Fatal("first-run success did not return to the mail view")
	}
	checkClean(t, tt, dt, dt2)
}

func TestEditAccountDialogKeepsMainContextAndDoesNotDuplicate(t *testing.T) {
	dir := t.TempDir()
	keys := testKeyring{}
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: keys}
	off := 30
	ac := mc.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming:    mc.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing:    mc.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"},
		OfflineDays: &off, CacheLimit: 2 << 30}
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	h := installTestWindows(t, a)
	b := &mailbox{Account: ac, Folder: "Archive", Folders: []mc.Folder{{Name: "Archive", Selectable: true}}}
	for j := 0; j < 120; j++ {
		b.Items = append(b.Items, mc.Summary{UID: imap.UID(j + 1), Validity: 5, MessageID: fmt.Sprintf("e%d", j),
			Subject: fmt.Sprintf("保留邮件 %03d", j), From: "June <june@example.org>", To: ac.Email,
			Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)})
	}
	a.Box.Set(b)
	chosen := b.Key(b.Items[2])
	msg := mc.Message{Summary: b.Items[2], Body: "编辑账户期间的阅读正文"}
	a.Chosen.Set(chosen)
	a.Message.Set(&msg)
	a.Query.Set("保留")
	search := &searchView{Query: "保留", Items: append([]mc.Summary(nil), b.Items...), Total: len(b.Items), Cached: len(b.Items)}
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
	click(tt, "设置")
	sw := h.last()
	stt := sw.testerNow()
	click(stt, "编辑邮箱")
	d := h.last()
	et := d.testerNow()
	if d.spec.parent != sw || !d.spec.modal || d.spec.title != "编辑邮箱" {
		t.Fatalf("edit dialog must be modal to settings: title=%q parent-settings=%v modal=%v", d.spec.title, d.spec.parent == sw, d.spec.modal)
	}
	// Opening the same dialog again focuses it instead of stacking windows.
	count, focus := h.count(), d.focusCount
	a.editAccount(ac.ID)
	if h.count() != count || d.focusCount != focus+1 {
		t.Fatal("duplicate edit-account dialog opened or existing dialog was not focused")
	}
	click(et, "显示名称")
	et.Key(ui.Ctrl, ui.KeyA)
	et.Type("新名字")
	click(et, "保存")
	waitUI(t, et, "account edit saved and dialog closed", func() bool {
		return !a.Locked.Peek() && d.IsDestroyed() && !a.formOpen()
	}, tt, stt)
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
	if sw.IsDestroyed() || !stt.HasText("新名字") || !a.settingsOpen() {
		t.Fatal("settings should remain open on the edited account")
	}
	if a.Search.Peek() != search || a.Query.Peek() != "保留" || a.Chosen.Peek() != chosen ||
		a.Message.Peek() == nil || a.Message.Peek().Body != msg.Body || a.Box.Peek().Folder != "Archive" ||
		a.Box.Peek().Account.Name != "新名字" || a.SearchScroll.Y() != scrollY {
		t.Fatal("same-scope account edit disturbed main selection, search or scroll")
	}
	if len(keys) != 0 {
		t.Fatal("blank passwords on edit wrote credentials", keys)
	}
	click(stt, "完成")
	if !sw.IsDestroyed() || a.settingsOpen() {
		t.Fatal("settings did not close")
	}
	tt.Frame()
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.Search.Peek() != search || a.SearchScroll.Y() != scrollY {
		t.Fatal("closing settings after edit disturbed main context")
	}
	checkClean(t, tt, stt, et)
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
	if c.win != w || w.spec.modal || w.spec.parent != nil || !w.spec.frameless {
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
	a.deliverMail = func(ctx context.Context, acc mc.Account, i mc.Identity, d mc.Draft) (string, []byte, error, error) {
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

func TestFormSaveCompletesAfterOwnerAndMainCloseWithComposeOpen(t *testing.T) {
	cfg, ac, _ := draftTestConfig()
	secrets := &blockingSecrets{release: make(chan struct{}), started: make(chan struct{})}
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: secrets}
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
	click(main, "设置")
	settingsWin := h.last()
	stt := settingsWin.testerNow()
	click(stt, "添加邮箱")
	dlg := h.last()
	dt := dlg.testerNow()
	click(dt, "手动设置")
	fill(dt, "邮件地址", "late@example.org")
	fill(dt, "IMAP 服务器", "127.0.0.1")
	fill(dt, "SMTP 服务器", "127.0.0.1")
	fill(dt, "收信密码", "read-code")
	fill(dt, "发信密码", "send-code")
	click(dt, "保存")
	select {
	case <-secrets.started:
	case <-time.After(4 * time.Second):
		t.Fatal("form save never reached the credential store")
	}
	if !a.Locked.Peek() || dlg.IsDestroyed() {
		t.Fatal("form should be locked and open while saving")
	}
	// Closing main destroys its owned settings window and the modal dialog.
	// The independent compose window remains and keeps a live UI context.
	h.main.Close()
	if !h.main.IsDestroyed() || !settingsWin.IsDestroyed() || !dlg.IsDestroyed() ||
		composeWin.IsDestroyed() || a.formOpen() || a.settingsOpen() {
		t.Fatal("owner close did not tear down only the owned window chain")
	}
	close(secrets.release)
	waitUI(t, ct, "late form completion delivered through compose window", func() bool {
		return !a.Locked.Peek() && len(a.Config.Peek().Accounts) == 2 && !a.formOpen()
	})
	loaded, err := st.Load()
	if err != nil || len(loaded.Accounts) != 2 || loaded.Accounts[1].Email != "late@example.org" {
		t.Fatalf("completed form save was not persisted: %+v %v", loaded.Accounts, err)
	}
	if a.Box.Peek().Account.ID != ac.ID {
		t.Fatal("closing the owner chain should keep the existing main account selection")
	}
	// The compose window is still usable after the late result.
	click(ct, "收件人")
	ct.Type("friend@example.org")
	if compose.closed || compose.To.Peek() != "friend@example.org" || !ct.HasText("收件人") {
		t.Fatal("compose window was disturbed by the form completion")
	}
	composeWin.destroy()
	checkClean(t, ct)
}
