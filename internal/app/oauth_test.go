package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestOAuthAccountEditor(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "")
	t.Setenv("MAILVELL_MICROSOFT_CLIENT_ID", "")
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: testKeyring{}}
	a := newApp(st, mc.Config{})
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	_, editor := openAccountsWindow(t, main, h)
	click := func(s string) {
		t.Helper()
		if err := editor.Click(s); err != nil {
			t.Fatal(err, editor.Texts())
		}
	}
	click("添加邮箱")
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

func TestOAuthSavedAccountEditor(t *testing.T) {
	p, err := mc.OAuthPreset(mailauth.Outlook, "user@example.org")
	if err != nil {
		t.Fatal(err)
	}
	ac := mc.Account{ID: "saved", Email: p.Incoming.Username, Incoming: p.Incoming, Outgoing: p.Outgoing, Grant: mailauth.Grant{Provider: mailauth.Outlook, ID: "test"}}
	a := newApp(mc.Store{Secrets: testKeyring{}}, mc.Config{Accounts: []mc.Account{ac}})
	defer a.stopSync()
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	_, editor := openAccountsWindow(t, main, h)
	if !editor.HasText("重新授权") || editor.HasText("收发服务器设置") || !editor.HasText("添加发件身份") {
		t.Fatal(editor.Texts())
	}
	checkClean(t, main, editor)
}
