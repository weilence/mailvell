package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/oauthmock"
)

type accountTransport struct{ loopback http.RoundTripper }

func (m accountTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Hostname() == "127.0.0.1" || r.URL.Hostname() == "localhost" {
		return m.loopback.RoundTrip(r)
	}
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Host + r.URL.Path {
	case "login.microsoftonline.com/common/oauth2/v2.0/token":
		w.WriteString(`{"access_token":"test","refresh_token":"synthetic","expires_in":3600,"scope":"Mail.ReadWrite Mail.Send User.Read"}`)
	case "graph.microsoft.com/v1.0/me":
		w.WriteString(`{"mail":"test@example.org"}`)
	case "graph.microsoft.com/v1.0/me/mailFolders/inbox":
		w.WriteString(`{"id":"inbox-id"}`)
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
	for _, test := range []struct {
		provider      oauth.Provider
		mode          account.Protocol
		label, option string
	}{
		{oauth.Google, account.Gmail, "Google 连接方式", "Gmail API（推荐）"},
		{oauth.Outlook, account.Graph, "微软连接方式", "Microsoft Graph（推荐）"},
		{oauth.Microsoft365, account.Graph, "微软连接方式", "Microsoft Graph（推荐）"},
	} {
		t.Run(string(test.provider), func(t *testing.T) {
			t.Setenv("MAILVELL_MICROSOFT_CLIENT_ID", "synthetic")
			t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "synthetic")
			transport := http.DefaultTransport
			http.DefaultTransport = accountTransport{transport}
			defer func() { http.DefaultTransport = transport }()
			p, err := account.OAuthPresetFor(test.provider, account.IMAP, "test@example.org")
			if err != nil {
				t.Fatal(err)
			}
			ac := account.Account{ID: "one", Email: p.Incoming.Username, Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: true, Grant: oauth.Grant{ID: "old", Provider: test.provider, Protocol: account.IMAP}}
			keys := testKeyring{ac.Grant.Key(): "old"}
			store := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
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
				if test.mode == account.Graph {
					scope := q.Get("scope")
					for _, want := range []string{"offline_access", "graph.microsoft.com/User.Read", "graph.microsoft.com/Mail.ReadWrite", "graph.microsoft.com/Mail.Send"} {
						if !strings.Contains(scope, want) || strings.Contains(scope, "outlook.office.com") {
							return errors.New("wrong Graph scopes")
						}
					}
				}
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
			click(test.label)
			click(test.option)
			click(test.label)
			click("IMAP + SMTP")
			if !editor.HasExactText("重新授权") || !editor.HasExactText("保存更改") || !a.AccountChanges() {
				t.Fatal("returning to saved protocol lost other edits", editor.Texts())
			}
			click(test.label)
			click(test.option)
			if editor.HasExactText("重新授权") || !editor.HasText("需要重新授权") || a.Config.Peek().Accounts[0].Protocol() != account.IMAP {
				t.Fatal(editor.Texts())
			}
			click("重新授权并保存")
			waitUI(t, editor, "save combined edits", func() bool { return !a.Locked.Peek() }, main)
			editor.Frame()
			saved, err := store.Load()
			if err != nil || saved.Accounts[0].Name != "Saved" || saved.Accounts[0].Protocol() != test.mode || a.AccountChanges() || keys[ac.Grant.Key()] != "" {
				t.Fatal(err, editor.Texts())
			}
			current := saved.Accounts[0]
			a.noteGrantFailure(current, current, oauth.ErrReauthorize)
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
		})
	}
}
