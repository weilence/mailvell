package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/oauthmock"
)

type accountTransport struct{ loopback http.RoundTripper }

func (m accountTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "127.0.0.1" {
		return m.loopback.RoundTrip(r)
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Host + r.URL.Path {
	case "oauth2.googleapis.com/token":
		w.WriteString(`{"access_token":"test","refresh_token":"synthetic","expires_in":3600}`)
	case "gmail.googleapis.com/gmail/v1/users/me/profile":
		w.WriteString(`{"emailAddress":"test@example.org"}`)
	default:
		return nil, errors.New("unexpected request")
	}
	return w.Result(), nil
}

func TestSaveProtocolAndRefreshCredentials(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "synthetic")
	transport := http.DefaultTransport
	http.DefaultTransport = accountTransport{transport}
	defer func() { http.DefaultTransport = transport }()
	p, err := account.OAuthPresetFor(mailauth.Google, account.IMAP, "test@example.org")
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{ID: "one", Email: p.Incoming.Username, Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: true, Grant: mailauth.Grant{ID: "old", Provider: mailauth.Google, Protocol: account.IMAP}}
	keys := testKeyring{ac.Grant.Key(): "old"}
	store := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	cfg := mc.Config{Accounts: []account.Account{ac}}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(store, cfg)
	a.stopSync()
	a.openBrowser = func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		_, err = oauthmock.Redirect(t.Context(), q.Get("redirect_uri"), url.Values{"code": {"synthetic"}, "state": {q.Get("state")}})
		return err
	}
	h := installTestWindows(t, a)
	main := ui.NewTester(a.view, 1080, 700)
	win, editor := openAccountsWindow(t, main, h)
	click := func(s string) {
		t.Helper()
		if err := editor.Click(s); err != nil {
			t.Fatal(err, editor.Texts())
		}
	}
	if b, ok := editor.AccessByRole(ui.RoleButton, "保存更改"); !ok || !b.Disabled {
		t.Fatal("clean account enabled save")
	}
	click("显示名称")
	editor.Type("Saved")
	if b, ok := editor.AccessByRole(ui.RoleButton, "保存更改"); !ok || b.Disabled {
		t.Fatal("name edit disabled save")
	}
	click("Google 连接方式")
	click("Gmail API（推荐）")
	click("Google 连接方式")
	click("IMAP + SMTP")
	if !editor.HasExactText("重新授权") || !editor.HasExactText("保存更改") || !a.AccountChanges() {
		t.Fatal("returning to saved protocol lost other edits", editor.Texts())
	}
	click("Google 连接方式")
	click("Gmail API（推荐）")
	if editor.HasExactText("重新授权") || !editor.HasText("需要重新授权") || a.Config.Peek().Accounts[0].Protocol() != account.IMAP {
		t.Fatal(editor.Texts())
	}
	click("重新授权并保存")
	waitUI(t, editor, "save combined edits", func() bool { return !a.Locked.Peek() }, main)
	editor.Frame()
	saved, err := store.Load()
	if err != nil || saved.Accounts[0].Name != "Saved" || saved.Accounts[0].Protocol() != account.Gmail || a.AccountChanges() || keys[ac.Grant.Key()] != "" {
		t.Fatal(err, editor.Texts())
	}
	current := saved.Accounts[0]
	a.noteGrantFailure(current, current, mailauth.ErrReauthorize)
	editor.Frame()
	if !editor.HasText("授权失效") {
		t.Fatal(editor.Texts())
	}
	click("显示名称")
	editor.Key(ui.Cmd, ui.KeyA)
	editor.Type("Unsaved")
	click("重新授权")
	waitUI(t, editor, "refresh credentials", func() bool { return !a.Locked.Peek() }, main)
	editor.Frame()
	after, err := store.Load()
	if err != nil || after.Accounts[0].Grant == current.Grant || after.Accounts[0].Name != "Saved" || !a.AccountChanges() || a.AccountEditorFor(current).Name.Peek() != "Unsaved" || !editor.HasText("已授权") {
		t.Fatal(err, editor.Texts())
	}
	win.Close()
	editor.Frame()
	if win.IsDestroyed() || !editor.HasText("继续编辑") {
		t.Fatal(editor.Texts())
	}
	click("继续编辑")
	if !a.AccountChanges() {
		t.Fatal("discarded changes while continuing")
	}
	win.Close()
	editor.Frame()
	click("放弃并关闭")
	if !win.IsDestroyed() || a.AccountChanges() {
		t.Fatal("retained discarded changes")
	}
	checkClean(t, main, editor)
}
