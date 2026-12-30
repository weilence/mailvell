package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestQuickSetupDuplicate(t *testing.T) {
	// Only exercise the local duplicate check. No network should be necessary.
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{{ID: "existing", Email: "test@163.com", Name: "Test"}}})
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
	if a.NewAccountEditor != nil || h.count() != 1 || st.HasText("新邮箱") || !tt.HasExactText("Test") {
		t.Fatal("cancel should discard only the draft and keep the mail view intact")
	}
	checkClean(t, tt, st)
}

// Account sync reads credentials while the settings window saves identities.
type concurrentKeyring struct {
	mu   sync.Mutex
	keys testKeyring
}

func (s *concurrentKeyring) Get(k string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys.Get(k)
}
func (s *concurrentKeyring) Set(k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys.Set(k, v)
}
func (s *concurrentKeyring) Delete(k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys.Delete(k)
}
func (s *concurrentKeyring) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.keys)
}

func TestManualAccountThenExtraIdentity(t *testing.T) {
	keys := &concurrentKeyring{keys: testKeyring{}}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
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
	tt.Frame()
	cfg, err := st.Load()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 0 || keys.count() != 2 {
		t.Fatal("incomplete account", err)
	}
	if a.Box.Peek().Account.ID == "" || !tt.HasText("local@example.org") {
		t.Fatal("first-run add must open the new account in the previous mail view", tt.Texts())
	}
	var draft *composer
	a.openComposer = func(c *composer) { draft = c }
	click(tt, "写邮件")
	if draft == nil || draft.account.ID != cfg.Accounts[0].ID || len(draft.Labels.Peek()) != 1 || draft.Labels.Peek()[0] != "local@example.org" {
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
	if !stt.HasText("请填写发件邮箱地址") || a.Locked.Peek() || keys.count() != 2 {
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
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 1 || keys.count() != 3 || cfg.Identities[0].AccountID != cfg.Accounts[0].ID {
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
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	newAccount := func(id, name, email string) account.Account {
		return account.Account{ID: id, Name: name, Email: email,
			Incoming: account.Endpoint{Host: "imap." + id + ".example", Port: "993", Username: email, Security: "TLS"},
			Outgoing: account.Endpoint{Host: "smtp." + id + ".example", Port: "465", Username: email, Security: "TLS"}}
	}
	main, side := newAccount("main", "主邮箱", "main@example.org"), newAccount("side", "副邮箱", "side@example.org")
	cfg := mc.Config{Accounts: []account.Account{main, side}, Identities: []account.Identity{
		{ID: "a-main", AccountID: main.ID, Email: "main-alias@example.net", Outgoing: account.Endpoint{Host: "smtp-main-alias.example", Port: "465", Security: "TLS"}},
		{ID: "a-side", AccountID: side.ID, Name: "Side Alias", Email: "side-alias@example.net", Outgoing: account.Endpoint{Host: "smtp-side-alias.example", Port: "587", Security: "STARTTLS"}},
	}}
	a := newApp(st, cfg)
	h := installTestWindows(t, a)
	b := &mailbox{Account: main, Folder: "INBOX", Folders: []mail.Folder{{Name: "INBOX", Selectable: true}}}
	a.Box.Set(b)
	tt := ui.NewTester(a.view, 1200, 750)
	click := func(target *ui.Tester, label string) {
		t.Helper()
		if err := target.Click(label); err != nil {
			t.Fatal(err, target.Texts())
		}
	}
	accountsWin, stt := openAccountsWindow(t, tt, h)
	click(stt, "副邮箱")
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
	if !tt.HasExactText("主邮箱") || tt.HasExactText("main@example.org") || a.Box.Peek().Account.ID != main.ID {
		t.Fatal("settings and identity editing must leave the main account unchanged")
	}
	accountsWin.Close()
	if !accountsWin.IsDestroyed() || a.accountsOpen() {
		t.Fatal("完成 should close the account management window")
	}
	checkClean(t, tt, stt)
}

func TestOAuthAccountEditor(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "")
	t.Setenv("MAILVELL_MICROSOFT_CLIENT_ID", "")
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: testKeyring{}}
	a := newApp(st, mc.Config{})
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	if err := main.Click("添加邮箱"); err != nil {
		t.Fatal(err)
	}
	editor := h.lastTester()
	click := func(s string) {
		t.Helper()
		if err := editor.Click(s); err != nil {
			t.Fatal(err, editor.Texts())
		}
	}
	click("邮件地址")
	editor.Type("user@example.org")
	for _, provider := range []string{"Google", "Outlook.com", "Microsoft 365"} {
		click(provider)
		waitUI(t, editor, provider, func() bool { return !a.Locked.Peek() && strings.Contains(a.NewAccountEditor.Error.Peek(), "CLIENT_ID") }, main)
		if a.Authorizing.Peek() || len(a.Config.Peek().Accounts) != 0 {
			t.Fatal("unconfigured provider published an account")
		}
	}
	for _, entry := range []struct{ email, action string }{
		{"test@gmail.com", "使用 Google 登录"}, {"test@hotmail.com", "使用 Outlook.com 登录"},
	} {
		click("邮件地址")
		editor.Key(ui.Cmd, ui.KeyA)
		editor.Type(entry.email)
		if entry.email == "test@gmail.com" {
			if editor.HasText("密码 / 授权码") || !editor.HasText("Google 连接方式") {
				t.Fatal(editor.Texts())
			}
			click("Google 连接方式")
			click("IMAP + SMTP")
			if !editor.HasText("密码 / 授权码") {
				t.Fatal(editor.Texts())
			}
			click("密码 / 授权码")
			editor.Type("synthetic")
			click("Google 连接方式")
			click("Gmail API（推荐）")
			if a.NewAccountEditor.Secret.Peek() != "" || editor.HasText("密码 / 授权码") {
				t.Fatal("password survived protocol change")
			}
		}
		if entry.email == "test@hotmail.com" && editor.HasText("密码 / 授权码") {
			t.Fatal("Outlook should only offer browser sign-in")
		}
		click(entry.action)
		waitUI(t, editor, entry.action, func() bool { return !a.Locked.Peek() && strings.Contains(a.NewAccountEditor.Error.Peek(), "CLIENT_ID") }, main)
	}
	click("手动设置")
	click("返回快速配置")
	click("取消")
	checkClean(t, main, editor)
}

func TestGoogleProtocolSwitchWithPendingWork(t *testing.T) {
	for _, kind := range []string{"memory archive", "disk archive", "failed operation"} {
		t.Run(kind, func(t *testing.T) {

			t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "")
			ac := account.Account{ID: "saved", Email: "test@example.org", Grant: oauth.Grant{Provider: oauth.Google, Protocol: account.Gmail, ID: "grant"}}
			a := newApp(mc.Store{Secrets: testKeyring{}}, mc.Config{Accounts: []account.Account{ac}})
			defer a.stopSync()
			if kind == "memory archive" {
				a.delivery.RecordArchiveFailure("", ac, ac.DefaultSender(), []byte("synthetic"))
			} else {
				disk, err := storage.Open(t.TempDir(), testutil.Keys)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { disk.Close() })
				a.disk = disk
				if kind == "disk archive" {
					if _, err := disk.QueueSent(t.Context(), ac, ac.DefaultSender(), []byte("synthetic")); err != nil {
						t.Fatal(err)
					}
				} else {
					op, err := disk.EnqueueOperation(t.Context(), ac, "INBOX", mail.Summary{UID: 1, Validity: 1}, storage.ActionSeen, "true")
					if err != nil {
						t.Fatal(err)
					}
					if err := disk.FailOperation(t.Context(), op, "synthetic"); err != nil {
						t.Fatal(err)
					}
				}
			}
			h := installTestWindows(t, a)
			main := ui.NewTester(a.view, 1080, 700)
			_, editor := openAccountsWindow(t, main, h)
			for _, label := range []string{"Google 连接方式", "IMAP + SMTP", "重新授权并保存"} {
				if err := editor.Click(label); err != nil {
					t.Fatal(err, editor.Texts())
				}
			}
			waitUI(t, editor, "pending work prevents switching", func() bool {
				return !a.Locked.Peek() && strings.Contains(a.AccountEditorFor(ac).Error.Peek(), "待归档")
			}, main)
			if a.Config.Peek().Accounts[0].Grant != ac.Grant || a.switchingAccount != "" {
				t.Fatal("changed account after failed switch")
			}
			if err := editor.Click("重置"); err != nil || !editor.HasText("重新授权") {
				t.Fatal(err, editor.Texts())
			}
			checkClean(t, main, editor)
		})
	}
}

func TestUpgradeAndRetainedAccountEdits(t *testing.T) {
	p, ok := account.LookupPreset("test@gmail.com")
	if !ok {
		t.Fatal("missing Gmail")
	}
	first := account.Account{ID: "one", Email: "test@gmail.com", Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: true}
	other := account.Account{ID: "two", Name: "Other", Email: "other@example.org"}
	a := newApp(mc.Store{Secrets: testKeyring{}}, mc.Config{Accounts: []account.Account{first, other}})
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	win, editor := openAccountsWindow(t, main, h)
	click := func(label string) {
		t.Helper()
		if err := editor.Click(label); err != nil {
			t.Fatal(err, editor.Texts())
		}
	}
	click("改用 Google 登录")
	click("Google 连接方式")
	click("Gmail API（推荐）")
	click("改用 Google 登录")
	if a.AccountChanges() || !editor.HasExactText("保存更改") {
		t.Fatal("upgrade cancellation retained changes", editor.Texts())
	}
	click("邮件地址")
	editor.Type("x")
	if b, ok := editor.AccessByRole(ui.RoleButton, "保存更改"); !ok || !b.Disabled {
		t.Fatal("changed address accepted without passwords")
	}
	click("重置")
	click("显示名称")
	editor.Type("未保存的名称")
	click("Other")
	win.Close()
	editor.Frame()
	click("继续编辑")
	click("test@gmail.com")
	if !editor.HasText("未保存的名称") {
		t.Fatal(editor.Texts())
	}
	click("重置")
	if a.AccountChanges() {
		t.Fatal("unexpected retained change")
	}
	click("添加发件身份")
	click("发件邮箱地址")
	editor.Type("alias@example.org")
	click("Other")
	win.Close()
	editor.Frame()
	click("放弃并关闭")
	if !win.IsDestroyed() || len(a.IdentityEditors) != 0 {
		t.Fatal("retained discarded identity")
	}
	checkClean(t, main, editor)
}

func TestOAuthSavedAccountEditor(t *testing.T) {
	p, err := account.OAuthPreset(oauth.Outlook, "user@example.org")
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{ID: "saved", Email: p.Incoming.Username, Incoming: p.Incoming, Outgoing: p.Outgoing, Grant: oauth.Grant{Provider: oauth.Outlook, ID: "test"}}
	a := newApp(mc.Store{Secrets: testKeyring{}}, mc.Config{Accounts: []account.Account{ac}})
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	_, editor := openAccountsWindow(t, main, h)
	if !editor.HasText("重新授权") || editor.HasText("收发服务器设置") || !editor.HasText("添加发件身份") {
		t.Fatal(editor.Texts())
	}
	checkClean(t, main, editor)
}

func TestDeleteAccount(t *testing.T) {
	cfg, ac, alias := draftTestConfig()
	other := account.Account{ID: "side", Name: "副邮箱", Email: "side@example.org", Grant: oauth.Grant{Provider: oauth.Google, ID: "grant"}}
	cfg.Accounts = append(cfg.Accounts, other)
	cfg.ImageSenders = []mc.ImageSender{{AccountID: ac.ID, Address: "sender@example.org"}}
	keys := testKeyring{ac.SecretKey(): "in", ac.DefaultSender().SecretKey(): "out", alias.SecretKey(): "alias", other.Grant.Key(): "oauth"}
	store := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(store, cfg)
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a.disk = disk
	defer closeOfflineApp(a)
	a.stopSync()
	h := installTestWindows(t, a)
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	rec := seedLocalDraft(t, disk, cfg, ac.ID, alias.ID, "写邮件")
	draft := a.buildRecovered(rec)
	main := ui.NewTester(a.view, 1200, 750)
	_, tt := openAccountsWindow(t, main, h)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("删除账号")
	capture(t, tt, "delete-account")
	click("取消")
	if len(a.Config.Peek().Accounts) != 2 || len(keys) != 4 {
		t.Fatal("cancel removed account")
	}
	remove := func() {
		click("删除账号")
		click("确认删除")
		waitUI(t, tt, "account deletion", func() bool { return !a.Locked.Peek() }, main)
		tt.Advance(300 * time.Millisecond)
	}
	id, err := disk.QueueSent(t.Context(), ac, alias, []byte("copy"))
	if err != nil {
		t.Fatal(err)
	}
	remove()
	if len(keys) != 4 || !tt.HasText("待归档") {
		t.Fatal(tt.Texts())
	}
	if err := disk.FinishSent(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	remove()
	saved, err := store.Load()
	if err != nil || len(saved.Accounts) != 1 || saved.Accounts[0].ID != other.ID || len(saved.Identities)+len(saved.ImageSenders) != 0 || len(keys) != 1 || keys[other.Grant.Key()] != "oauth" || a.Box.Peek().Account.ID != other.ID {
		t.Fatal(err, tt.Texts())
	}
	if draft.From.Peek() != chooseSenderLabel || len(draft.Labels.Peek()) != 1 || draft.Body.Peek() != rec.Body {
		t.Fatal("draft not preserved")
	}
	if got, err := disk.Draft(t.Context(), rec.ID); err != nil || !sameDraftAttachments(got.Attachments, rec.Attachments) {
		t.Fatal(err)
	}
	remove()
	saved, err = store.Load()
	if err != nil || len(saved.Accounts)+len(keys) != 0 || a.Box.Peek().Account.ID != "" || !tt.HasText("还没有邮箱账户") {
		t.Fatal(err, tt.Texts())
	}
	checkClean(t, tt, main)
}
