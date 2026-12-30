package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestStartupFolderRefreshKeepsPendingInboxPage(t *testing.T) {
	ac := account.Account{ID: "local", Email: "user@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a.disk = disk
	a.stopSync()
	a.syncs = nil
	defer closeOfflineApp(a)
	page := storage.Page{Items: []mail.Summary{{UID: 7, Validity: 3, Subject: "启动缓存邮件"}}}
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

func TestEmptyFolderAfterRestart(t *testing.T) {
	for _, ac := range []account.Account{
		{ID: "imap"},
		{ID: "gmail-imap"},
		{ID: "gmail", Grant: oauth.Grant{ID: "grant", Provider: oauth.Google}},
		{ID: "outlook", Grant: oauth.Grant{ID: "grant", Provider: oauth.Outlook, Protocol: account.Graph}},
	} {
		t.Run(ac.ID, func(t *testing.T) {
			dir := t.TempDir()
			disk, err := storage.Open(dir, testutil.Keys)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			switch ac.ID {
			case "outlook":
				err = disk.ApplySync(ctx, ac, "RSS", protocol.SyncChanges{Validity: 1, Cursor: "delta"})
			case "gmail-imap":
				err = disk.StoreGmailIMAP(ctx, ac, "RSS", protocol.GmailIMAPPage{Source: "All", Validity: 1}, nil)
			default:
				err = disk.StorePage(ctx, ac, "RSS", storage.Page{Cursor: "1", Validity: 1}, true)
			}
			disk.Close()
			if err != nil {
				t.Fatal(err)
			}
			a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
			a.stopSync()
			a.syncs = nil
			a.disk, err = storage.Open(dir, testutil.Keys)
			if err != nil {
				t.Fatal(err)
			}
			defer closeOfflineApp(a)
			tt := ui.NewTester(a.view, 1200, 750)
			defer tt.Close()
			for _, folder := range []string{"RSS", "Unknown"} {
				a.open(ac, folder)
				// Hold the network pass pending while the local read completes.
				a.setStatus(statusSyncing, "正在同步…")
				waitUI(t, tt, "local page", func() bool { return !a.LocalFolderLoading.Peek() })
				tt.Advance(time.Second)
				known := folder == "RSS"
				if tt.HasText("当前文件夹为空") != known || tt.HasText("正在刷新邮件…") == known {
					t.Fatal(folder, tt.Texts())
				}
			}
			checkClean(t, tt)
		})
	}
}

func TestFolderOpenWaitsForLocalPage(t *testing.T) {
	for _, ac := range []account.Account{
		{ID: "imap"},
		{ID: "outlook", Grant: oauth.Grant{ID: "grant", Provider: oauth.Outlook, Protocol: account.Graph}},
	} {
		t.Run(ac.ID, func(t *testing.T) {
			disk, err := storage.Open(t.TempDir(), testutil.Keys)
			if err != nil {
				t.Fatal(err)
			}
			a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
			a.stopSync()
			a.syncs = nil
			a.disk = disk
			defer closeOfflineApp(a)
			tt := ui.NewTester(a.view, 1200, 750)
			defer tt.Close()
			// A missing IMAP page and an empty Graph query both finish the read.
			a.open(ac, "Archive")
			if !a.LocalFolderLoading.Peek() {
				t.Fatal("empty placeholder presented as a loaded folder")
			}
			a.applyFolders(ac, searchFolders())
			waitUI(t, tt, "empty folder after local read", func() bool {
				return !a.LocalFolderLoading.Peek() && tt.HasText("当前文件夹为空")
			})
			checkClean(t, tt)
		})
	}
}

func TestGmailSwitchReadsSharedLabelsOffline(t *testing.T) {
	ctx := t.Context()
	ac := account.Account{ID: "gmail", Name: "离线邮箱", Email: "user@example.org", Grant: oauth.Grant{Provider: oauth.Google, ID: "grant"}}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	s := mail.Summary{UID: 1, Validity: 1, Subject: "跨标签邮件", RemoteID: "one", Labels: "INBOX"}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Validity: 1, Cursor: "1", Items: []mail.Summary{s}}, true); err != nil {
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
	if !a.LocalFolderLoading.Peek() {
		t.Fatal("expected a pending local read")
	}
	waitUI(t, tt, "All Mail before its first network page", func() bool {
		return !a.LocalFolderLoading.Peek() && tt.HasText("跨标签邮件")
	})
	all := [2]string{ac.ID, "ALL"}
	before := a.folderRevision[all]
	a.open(ac, "ALL")
	if len(a.Box.Peek().Items) != 1 {
		t.Fatal("reopening the visible label cleared its rows before the local read")
	}
	waitUI(t, tt, "visible label rechecked", func() bool { return a.folderRevision[all] > before })
	if _, err = disk.EnqueueOperation(ctx, ac, "INBOX", s, storage.ActionMove, "ALL"); err != nil {
		t.Fatal(err)
	}
	old := a.folderRevision[[2]string{ac.ID, "INBOX"}]
	a.open(ac, "INBOX")
	waitUI(t, tt, "archive invalidates the old inbox snapshot", func() bool {
		return a.folderRevision[[2]string{ac.ID, "INBOX"}] > old && !tt.HasText("跨标签邮件") && tt.HasText("当前文件夹为空")
	})
	a.open(ac, "ALL")
	waitUI(t, tt, "archived mail remains in All Mail", func() bool { return tt.HasText("跨标签邮件") })
	checkClean(t, tt)
}
