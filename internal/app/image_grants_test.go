package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"testing"
)

func TestLoadImagesSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	ac := cacheTestAccount()
	item := mc.Summary{UID: 1, Validity: 3, Subject: "Pictures", From: "sender@example.org", Seen: true, Cached: true}
	for _, restart := range []bool{false, true} {
		disk, err := mailcache.OpenCurrent(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !restart {
			seedCachedBody(t, disk, ac, "INBOX", item, []byte("Content-Type: text/html\r\n\r\n<img src='https://example.org/image'>"))
		}
		m, err := disk.Message(t.Context(), ac, "INBOX", item)
		if err != nil {
			t.Fatal(err)
		}
		a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{ac}})
		a.disk = disk
		box := &mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{item}}
		a.Box.Set(box)
		a.Message.Set(&m)
		a.Chosen.Set(box.Key(item))
		tt := ui.NewTester(a.view, 1200, 750)
		if restart != m.RemoteImagesAllowed || !tt.HasText("HTML 预览不可用，显示纯文本") || tt.HasText("远程图片未加载") == restart {
			t.Fatal(restart, tt.Texts())
		}
		if !restart {
			if err := tt.Click("加载图片"); err != nil || tt.HasText("远程图片未加载") {
				t.Fatal(err, tt.Texts())
			}
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
		tt.Close()
		a.imageWrites.Wait()
		if err := disk.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
