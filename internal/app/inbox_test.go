package app

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestInboxThroughView(t *testing.T) {
	for _, action := range []string{"archive", "moveMenu", "contextMenu"} {
		t.Run(action, func(t *testing.T) { testInboxAction(t, action) })
	}
}

func testInboxAction(t *testing.T, action string) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, false, "INBOX", "Archive")
	u := srv.User
	if _, err := u.Append("INBOX", strings.NewReader("From: sender@example.org\r\nSubject: Project\r\nContent-Type: text/plain\r\n\r\nLocal message"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	if action == "contextMenu" {
		if _, err := u.Append("INBOX", strings.NewReader("From: second@example.org\r\nSubject: Second\r\n\r\nOther body"), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	host, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{{ID: "local", Name: "Local", Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}}})
	a.client.Roots = srv.Roots
	dir := t.TempDir()
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		a.stop()
		a.stopPrefetch()
		a.stopSync()
		a.stopQueue()
		a.disk.Close()
	}()
	tt := ui.NewTester(a.start, 1200, 750)
	wait := func(text string) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for !tt.HasText(text) {
			if time.Now().After(until) {
				t.Fatal(text, tt.Texts())
			}
			runtime.Gosched()
			tt.Frame()
		}
	}
	wait("Project")
	if action == "contextMenu" {
		wait("已加载 2 封    ·    可离线阅读 2 封")
		if !slices.Contains(tt.Texts(), "2") {
			t.Fatal(tt.Texts())
		}
		if err := tt.Click("Project"); err != nil {
			t.Fatal(err)
		}
		wait("Local message")
		wait("标为未读")
		if !slices.Contains(tt.Texts(), "1") {
			t.Fatal(tt.Texts())
		}
		chosen := a.Chosen.Peek()
		tt.SetSystemMenus(true)
		second, ok := tt.Find("Second")
		if !ok {
			t.Fatal(tt.Texts())
		}
		tt.RightClickAt(second.Center())
		if err := tt.ChooseMenuItem("标为已读"); err != nil {
			t.Fatal(err, tt.Menu())
		}
		wait("待同步操作已完成")
		if a.Chosen.Peek() != chosen || !tt.HasText("Local message") || slices.Contains(tt.Texts(), "1") {
			t.Fatal("changed selection or stale unread count", tt.Texts())
		}
		items, err := a.client.List(t.Context(), a.Box.Peek().Account, "INBOX", 0, 2)
		if err != nil || len(items) != 2 || !items[0].Seen || !items[1].Seen {
			t.Fatal("wrong right-click target", err)
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
		return
	}
	wait("已加载 1 封    ·    可离线阅读 1 封")
	if item := a.Box.Peek().Items[0]; item.Preview != "Local message" || item.HasAttachments {
		t.Fatalf("prefetched preview metadata missing: %+v", item)
	}
	if !tt.HasText("Local message") {
		t.Fatal("cached preview is not shown in the list", tt.Texts())
	}
	if !slices.Contains(tt.Texts(), "1") {
		t.Fatal("missing server unread count", a.Box.Peek().Folders)
	}
	if a.Box.Peek().Items[0].Seen {
		t.Fatal("prefetch marked message read")
	}
	original := a.Box.Peek()
	items, e := a.client.List(t.Context(), original.Account, "INBOX", 0, 1)
	if e != nil || len(items) != 1 || items[0].Seen {
		t.Fatal("server flags changed during prefetch", e)
	}
	// A truncated cache file must be replaced from IMAP, not rendered.
	files, err := filepath.Glob(filepath.Join(dir, "messages", "*", "*", "*.eml.zst"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing prefetched file", err)
	}
	if err = os.WriteFile(files[0], []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
	wait("标为未读")
	if err := tt.Click("标为未读"); err != nil {
		t.Fatal(err)
	}
	wait("标为已读")
	if action == "moveMenu" {
		tt.SetSystemMenus(true)
		if err := tt.Click("移动到"); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem("归档"); err != nil {
			t.Fatal(err)
		}
	} else if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err)
	}
	wait("选择一封邮件")
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("已加载 1 封    ·    可离线阅读 1 封")
	waitUI(t, tt, "queued operation settles", func() bool {
		return a.QueuePending.Peek() == 0 && a.QueueFailed.Peek() == 0
	})
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	// Close both server and database, then start a fresh UI with no network.
	a.stop()
	a.stopPrefetch()
	a.stopSync()
	a.stopQueue()
	srv.Close()
	if err = a.disk.Close(); err != nil {
		t.Fatal(err)
	}
	a = newApp(a.store, *a.Config.Peek())
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	tt = ui.NewTester(a.start, 1200, 750)
	if !tt.HasText("归档") {
		t.Fatal("cached folders missing from first frame", tt.Texts())
	}
	if tt.HasText("Project") {
		t.Fatal("moved mail resurrected")
	}
	if err = tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	wait("Project")
	wait("已加载 1 封    ·    可离线阅读 1 封")
	wait("同步未完成")
	if err = tt.Click("Project"); err != nil {
		t.Fatal(err)
	}
	wait("Local message")
	wait("标为未读")
	wait("待同步 1 项")
	wait("同步未完成")
}

func TestIncrementalRefresh(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, false, "INBOX", "Archive")
	u := srv.User
	for _, msg := range []string{
		"From: sender@example.org\r\nSubject: Project\r\nContent-Type: text/plain\r\n\r\nLocal message",
		"From: second@example.org\r\nSubject: Second\r\nContent-Type: text/plain\r\n\r\nOther body",
	} {
		if _, err := u.Append("INBOX", strings.NewReader(msg), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	host, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{{ID: "local", Name: "Local", Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}}})
	a.client.Roots = srv.Roots
	a.disk, err = mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		a.stop()
		a.stopPrefetch()
		a.stopSync()
		a.stopQueue()
		a.disk.Close()
	}()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "initial sync", func() bool { return tt.HasText("已加载 2 封    ·    可离线阅读 2 封") })
	waitUI(t, tt, "initial previews", func() bool { return tt.HasText("Local message") && tt.HasText("Other body") })

	// Another client adds a message, reads Project and moves Second away
	// while this window is open.
	ac := a.Box.Peek().Account
	items, err := a.client.List(t.Context(), ac, "INBOX", 0, 100)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	bySubject := map[string]mc.Summary{}
	for _, s := range items {
		bySubject[s.Subject] = s
	}
	if err = a.client.SetSeen(t.Context(), ac, "INBOX", bySubject["Project"], true); err != nil {
		t.Fatal(err)
	}
	if err = a.client.Move(t.Context(), ac, "INBOX", bySubject["Second"], "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Append("INBOX", strings.NewReader("From: fresh@example.org\r\nSubject: Fresh\r\nContent-Type: text/plain\r\n\r\nFresh body"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("刷新"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "incremental refresh", func() bool {
		b := a.Box.Peek()
		if len(b.Items) != 2 || b.Items[0].Subject != "Fresh" || b.Items[1].Subject != "Project" {
			return false
		}
		return b.Items[1].Seen && b.Items[1].Cached && b.Items[1].Preview == "Local message" && b.Items[0].Cached && b.Items[0].Preview == "Fresh body"
	})
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "cached body still opens", func() bool { return tt.HasText("Local message") })
	if !tt.HasText("已加载 2 封    ·    可离线阅读 2 封") {
		t.Fatal(tt.Texts())
	}
	checkClean(t, tt)
}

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

func TestRestartRestoresCachedPagesAcrossFolders(t *testing.T) {
	dir := t.TempDir()
	ac := mc.Account{ID: "local", Email: "user@example.org"}
	disk, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for folder, count := range map[string]int{"INBOX": 150, "Archive": 211} {
		for end := count; end > 0; end -= 100 {
			page := mailcache.Page{Folders: searchFolders(), More: end > 100 || folder == "Archive"}
			for i := end; i > max(0, end-100); i-- {
				page.Items = append(page.Items, mc.Summary{UID: imap.UID(i), Validity: 3, Subject: fmt.Sprintf("%s %d", folder, i)})
			}
			if err := disk.StorePage(t.Context(), ac, folder, page, end == count); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{}, mc.Config{Accounts: []mc.Account{ac}})
	a.stopSync()
	a.syncs = nil
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOfflineApp(a)
	a.restoreFolders()
	tt := ui.NewTester(a.start, 1200, 750)
	check := func(folder string, count int, more bool) {
		waitUI(t, tt, folder, func() bool {
			b := a.Box.Peek()
			return b.Folder == folder && len(b.Items) == count && b.Items[count-1].UID == 1 && b.More == more &&
				tt.HasText(fmt.Sprintf("已加载 %d 封    ·    可离线阅读 0 封", count))
		})
	}
	check("INBOX", 150, false)
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	check("Archive", 211, true)
	checkClean(t, tt)
}
