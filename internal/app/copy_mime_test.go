package app

import (
	"encoding/base64"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func TestCopyOriginalMIME(t *testing.T) {
	const original = "Subject: Original\r\nX-Trace: first\r\n\tsecond\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=sample\r\n\r\n--sample\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n=3E=3E Quote\r\n--sample\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=test.bin\r\nContent-Transfer-Encoding: base64\r\n\r\nAAEC\r\n--sample--\r\n"
	for _, thread := range []bool{false, true} {
		ac := cacheTestAccount()
		item := mail.Summary{UID: 1, Validity: 3, Subject: "Original", From: "a@example.org", MessageID: "root", Seen: thread, Cached: true}
		selected := item
		items := []mail.Summary{item}
		if thread {
			selected = mail.Summary{UID: 2, Validity: 3, Subject: "Re: Original", Parent: "root", MessageID: "reply", Seen: true, Cached: true}
			items = []mail.Summary{selected, item}
		}
		disk, err := storage.Open(t.TempDir(), testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		defer disk.Close()
		ctx := t.Context()
		if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Items: items}, true); err != nil {
			t.Fatal(err)
		}
		if err = disk.PutBody(ctx, ac, "INBOX", item, []byte(original)); err != nil {
			t.Fatal(err)
		}
		if thread {
			if err = disk.PutBody(ctx, ac, "INBOX", selected, []byte("Subject: Reply\r\n\r\nDifferent")); err != nil {
				t.Fatal(err)
			}
		}
		a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []account.Account{ac}})
		a.disk = disk
		box := &mailbox{Account: ac, Folder: "INBOX", Items: items}
		a.Box.Set(box)
		a.Message.Set(&mail.Message{Summary: selected, Body: "Decoded only"})
		a.Chosen.Set(box.Key(selected))
		tt := ui.NewTester(a.view, 1200, 750)
		defer tt.Close()
		if thread {
			if err := tt.Click("展开线程"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(item.From + " " + item.Subject + " 可离线阅读"); err != nil {
				t.Fatal(err, tt.Texts())
			}
			uitest.Wait(t, tt, "earlier message selected", func() bool {
				return a.Chosen.Peek() == box.Key(item) && a.Message.Peek() != nil && a.Message.Peek().Summary.UID == item.UID
			})
		}
		if err = tt.Click("复制原始 MIME"); err != nil {
			t.Fatal(err, tt.Texts())
		}
		uitest.Wait(t, tt, "original MIME copied", func() bool { return tt.Clipboard() != "" })
		if tt.Clipboard() != original || a.Chosen.Peek() != box.Key(item) || a.QueuePending.Peek() != 0 {
			t.Fatal("wrong MIME or changed mailbox", thread)
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
	}
}

func TestBinaryMIMEClipboard(t *testing.T) {
	for _, raw := range []string{"\xff\xfe", "a\x00b"} {
		text, _ := mimeClipboard([]byte(raw))
		b, err := base64.StdEncoding.DecodeString(text)
		if err != nil || string(b) != raw {
			t.Fatal("binary MIME lost")
		}
	}
}
