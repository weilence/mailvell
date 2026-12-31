package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	view "github.com/weilence/mailvell/internal/ui"
)

func TestReadingSessionRestart(t *testing.T) {
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ac := cacheTestAccount()
	cfg := mc.Config{Accounts: []account.Account{{ID: "other"}, ac}}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: testKeyring{}}
	path := filepath.Join(filepath.Dir(st.Path), "session.json")
	const folder = "Apache"
	ctx := t.Context()
	if err = disk.SaveFolders(ctx, ac, []mail.Folder{{Name: folder, Selectable: true}}); err != nil {
		t.Fatal(err)
	}
	var items []mail.Summary
	for i := 45; i > 0; i-- {
		items = append(items, mail.Summary{UID: mail.LocalID(i), Validity: 23, Subject: "private subject"})
	}
	if err = disk.StorePage(ctx, ac, folder, storage.Page{Items: items}, true); err != nil {
		t.Fatal(err)
	}
	if err = disk.PutBody(ctx, ac, folder, items[20], []byte("Subject: private subject\r\n\r\nprivate text")); err != nil {
		t.Fatal(err)
	}
	box := mailbox{Account: ac, Folder: folder}
	k := box.Key(items[20])
	pos := view.Position{Key: box.Key(items[17]), Offset: 11}
	branch := view.FolderBranch{Scope: storage.Scope(ac), ID: folder}
	saved := sessionState{Branches: []view.FolderBranch{branch}, Scope: storage.Scope(ac), Folder: folder, Sidebar: map[string]bool{"other": false}, Reading: view.ReadingSession{Selected: k, List: pos}}
	if err = writeSession(st.Keys, path, saved); err != nil {
		t.Fatal(err)
	}
	start := func(mode string) *app {
		a := newApp(st, cfg)
		a.stopSync()
		a.syncs = nil
		a.disk = disk
		a.restoreFolders()
		a.Startup.Set(mode)
		a.prepareSession()
		return a
	}
	var before float32
	for pass := range 2 {
		if pass == 1 {
			items = append([]mail.Summary{{UID: 46, Validity: 23}}, items...)
			if err = disk.StorePage(ctx, ac, folder, storage.Page{Items: items}, true); err != nil {
				t.Fatal(err)
			}
		}
		func() {
			a := start(view.ResumeReading)
			defer a.sessions.close()
			tt := ui.NewTester(a.start, 1280, 820)
			defer func() { tt.Close(); a.warmReads.Wait(); a.stopDrafts(); a.imageWrites.Wait() }()
			waitUI(t, tt, "local session", func() bool { return !a.Restoring.Peek() })
			tt.Frame()
			if !a.ExpandedFolders.PeekHas(branch) || a.Chosen.Peek() != k || a.Message.Peek() == nil || a.Expanded["other"].Peek() || a.Box.Peek().Items[a.Box.Peek().Find(k)].Seen {
				t.Fatal("lost selection, body, sidebar or unread flag", pass, a.Chosen.Peek())
			}
			order := view.FolderOrder{Parent: view.FolderBranch{Scope: storage.Scope(ac)}, IDs: []string{folder, "INBOX"}}
			if pass == 0 {
				a.FolderOrders.Set([]view.FolderOrder{order})
				a.Pinned.Set([]view.FolderBranch{branch})
				tt.Frame()
			} else if got := a.FolderOrders.Peek(); len(got) != 1 || got[0].Parent != order.Parent || !slices.Equal(got[0].IDs, order.IDs) {
				t.Fatal("lost local folder order on restart", got)
			} else if got := a.Pinned.Peek(); !slices.Equal(got, []view.FolderBranch{branch}) {
				t.Fatal("lost pinned folder on restart", got)
			}
			if y := a.ListScroll.Y(); y <= 0 || pass == 1 && y <= before {
				t.Fatal("list did not follow inserted row", y, before)
			} else {
				before = y
			}
			if got := a.ListPosition.Peek(); got != pos {
				t.Fatalf("list anchor %+v want %+v", got, pos)
			}
			checkClean(t, tt)
		}()
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte(ac.Email)) {
			t.Fatal("invalid session file", err)
		}
	}
	for _, mode := range []string{view.ResumeFolder, view.OpenInbox} {
		a := start(mode)
		a.sessions.close()
		if mode == view.ResumeFolder && (a.Box.Peek().Folder != folder || a.Resume == nil || a.Resume.Selected.UID != 0) {
			t.Fatal("folder preference")
		}
		if mode == view.OpenInbox && (a.Box.Peek().Folder != "INBOX" || a.Resume != nil) {
			t.Fatal("inbox preference")
		}
	}
	if err = disk.StorePage(ctx, ac, folder, storage.Page{Items: []mail.Summary{{UID: mail.LocalID(k.UID), Validity: 24}}}, true); err != nil {
		t.Fatal(err)
	}
	func() {
		a := start(view.ResumeReading)
		defer a.sessions.close()
		tt := ui.NewTester(a.start, 1280, 820)
		defer func() { tt.Close(); a.warmReads.Wait(); a.stopDrafts(); a.imageWrites.Wait() }()
		waitUI(t, tt, "new validity", func() bool { return !a.Restoring.Peek() })
		if a.Chosen.Peek().UID != 0 || a.Message.Peek() != nil {
			t.Fatal("reused UID after UIDVALIDITY changed")
		}
		checkClean(t, tt)
	}()
	cfg.Accounts[1].Incoming.Host = "changed.example.org"
	a := start(view.ResumeReading)
	a.sessions.close()
	if a.Restoring.Peek() {
		t.Fatal("reused session across endpoint change")
	}
}

func TestStartupWithoutReadingSession(t *testing.T) {
	for _, name := range []string{"welcome", "inbox", "invalid-session"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
			disk, err := storage.Open(t.TempDir(), testutil.Keys)
			if err != nil {
				t.Fatal(err)
			}
			defer disk.Close()
			var cfg mc.Config
			if name != "welcome" {
				ac := cacheTestAccount()
				cfg.Accounts = []account.Account{ac}
				seedCachedBody(t, disk, ac, "INBOX", mail.Summary{UID: 4, Validity: 1, Subject: "Unread"}, []byte("Subject: Unread\r\n\r\ntext"))
			}
			if name == "invalid-session" {
				if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			a := newApp(st, cfg)
			a.stopSync()
			a.syncs = nil
			a.disk = disk
			a.restoreFolders()
			a.prepareSession()
			defer a.sessions.close()
			tt := ui.NewTester(a.start, 1280, 820)
			defer func() { tt.Close(); a.warmReads.Wait(); a.stopDrafts(); a.imageWrites.Wait() }()
			if name == "welcome" {
				if !tt.HasText("欢迎使用 Mailvell") || !tt.HasText("添加邮箱") || tt.HasText("写邮件") {
					t.Fatal("welcome must replace mailbox panes")
				}
			} else {
				waitUI(t, tt, "cached inbox", func() bool { return len(a.Box.Peek().Items) == 1 })
				if a.Box.Peek().Folder != "INBOX" || a.Chosen.Peek().UID != 0 || a.Message.Peek() != nil || !tt.HasText("选择一封邮件阅读") {
					t.Fatal("expected inbox without automatic selection")
				}
			}
			checkClean(t, tt)
		})
	}
}
