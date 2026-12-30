package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestLoadImagesSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	ac := cacheTestAccount()
	item := mail.Summary{UID: 1, Validity: 3, Subject: "Pictures", From: "sender@example.org", Seen: true, Cached: true}
	for _, restart := range []bool{false, true} {
		disk, err := storage.OpenCurrent(dir, testutil.Keys)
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
		a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []account.Account{ac}})
		a.disk = disk
		box := &mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{item}}
		a.Box.Set(box)
		a.Message.Set(&m)
		a.Chosen.Set(box.Key(item))
		// Exercise the persistence callback independently of the native web engine.
		tt := ui.NewTester(func() {
			if !restart {
				ui.Current().Post(func() { a.actions().GrantImages(a.Chosen.Peek(), m.BodyHash) })
			}
		}, 400, 120)
		if restart != m.RemoteImagesAllowed {
			t.Fatal(restart, tt.Texts())
		}
		tt.Frame()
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
