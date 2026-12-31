package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestBatchMarkReadOffline(t *testing.T) {
	ac := account.Account{ID: "local", Email: "team@example.org"}
	folders := []mail.Folder{{Name: "INBOX", Selectable: true, CountKnown: true, Unseen: 2}}
	items := []mail.Summary{{UID: 2, Validity: 4, Subject: "Re: Planning", Parent: "one"}, {UID: 1, Validity: 4, Subject: "Planning", MessageID: "one"}}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.StorePage(t.Context(), ac, "INBOX", storage.Page{Folders: folders, Items: items}, true); err != nil {
		t.Fatal(err)
	}
	a := searchTestApp(t, ac, folders, disk)
	defer closeOfflineApp(a)
	tt := ui.NewTester(a.view, 1200, 760)
	defer tt.Close()
	for _, label := range []string{"选择", "选择会话 Re: Planning", "批量标为已读"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	waitUI(t, tt, "batch saved locally", func() bool { return !a.Locked.Peek() && a.QueuePending.Peek() == 2 })
	box := a.Box.Peek()
	if !box.Items[0].Seen || !box.Items[1].Seen || box.Folders[0].Unseen != 0 || a.Chosen.Peek() != (key{}) {
		t.Fatal(box, tt.Texts())
	}
	checkClean(t, tt)
}
