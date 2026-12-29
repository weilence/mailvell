package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestStartupFolderRefreshKeepsPendingInboxPage(t *testing.T) {
	ac := account.Account{ID: "local", Email: "user@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	disk, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.disk = disk
	a.stopSync()
	a.syncs = nil
	defer closeOfflineApp(a)
	page := mailcache.Page{Items: []mail.Summary{{UID: 7, Validity: 3, Subject: "启动缓存邮件"}}}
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

func TestGmailSwitchReadsSharedLabelsOffline(t *testing.T) {
	ctx := t.Context()
	ac := account.Account{ID: "gmail", Name: "离线邮箱", Email: "user@example.org", Grant: mailauth.Grant{Provider: mailauth.Google, ID: "grant"}}
	disk, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := mail.Summary{UID: 1, Validity: 1, Subject: "跨标签邮件", RemoteID: "one", Labels: "INBOX"}
	if err = disk.StorePage(ctx, ac, "INBOX", mailcache.Page{Validity: 1, Cursor: "1", Items: []mail.Summary{s}}, true); err != nil {
		t.Fatal(err)
	}
	folders := []mail.Folder{{Name: "INBOX", Selectable: true, Role: mail.RoleInbox}, {Name: "ALL", Selectable: true, Role: mail.RoleAll}}
	a := searchTestApp(t, ac, folders, disk)
	defer closeOfflineApp(a)
	a.stopSync()
	a.syncs = nil
	a.storeCachedSnapshot(a.Box.Peek())
	tt := ui.NewTester(a.view, 1200, 750)
	a.open(ac, "ALL")
	waitUI(t, tt, "All Mail before its first network page", func() bool { return tt.HasText("跨标签邮件") })
	if _, err = disk.EnqueueOperation(ctx, ac, "INBOX", s, mailcache.ActionMove, "ALL"); err != nil {
		t.Fatal(err)
	}
	old := a.folderRevision[[2]string{ac.ID, "INBOX"}]
	a.open(ac, "INBOX")
	waitUI(t, tt, "archive invalidates the old inbox snapshot", func() bool {
		return a.folderRevision[[2]string{ac.ID, "INBOX"}] > old && !tt.HasText("跨标签邮件")
	})
	a.open(ac, "ALL")
	waitUI(t, tt, "archived mail remains in All Mail", func() bool { return tt.HasText("跨标签邮件") })
	checkClean(t, tt)
}
