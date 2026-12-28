package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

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
