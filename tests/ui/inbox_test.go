package ui_test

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

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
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
	dir := t.TempDir()
	ac := account.Account{ID: "local", Name: "Local", Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	client := loopbackClient(ac, srv.Roots)
	a, tt := openInbox(t, dir, ac, client, false)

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
	waitCached := func(count int) {
		t.Helper()
		uitest.Wait(t, tt, "cached messages", func() bool {
			items := a.Snapshot().Box.Items
			if len(items) != count {
				return false
			}
			for _, item := range items {
				if !item.Cached {
					return false
				}
			}
			return true
		})
	}
	wait("Project")
	if action == "contextMenu" {
		waitCached(2)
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
		chosen := a.Snapshot().Chosen
		tt.SetSystemMenus(true)
		second, ok := tt.Find("Second")
		if !ok {
			t.Fatal(tt.Texts())
		}
		tt.RightClickAt(second.Center())
		if err := tt.ChooseMenuItem("标为已读"); err != nil {
			t.Fatal(err, tt.Menu())
		}
		uitest.Wait(t, tt, "mark read synchronized", func() bool {
			frame := a.Snapshot()
			return frame.Status == "待同步操作已完成" && frame.QueuePending == 0 && !frame.Locked
		})
		if a.Snapshot().Chosen != chosen || !tt.HasText("Local message") || slices.Contains(tt.Texts(), "1") {
			t.Fatal("changed selection or stale unread count", tt.Texts())
		}
		items, err := client.List(t.Context(), a.Snapshot().Box.Account, "INBOX", 0, 2)
		if err != nil || len(items) != 2 || !items[0].Seen || !items[1].Seen {
			t.Fatal("wrong right-click target", err)
		}
		if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
		return
	}
	waitCached(1)
	if item := a.Snapshot().Box.Items[0]; item.Preview != "Local message" || item.HasAttachments {
		t.Fatalf("prefetched preview metadata missing: %+v", item)
	}
	if !tt.HasText("Local message") {
		t.Fatal("cached preview is not shown in the list", tt.Texts())
	}
	if !slices.Contains(tt.Texts(), "1") {
		t.Fatal("missing server unread count", a.Snapshot().Box.Folders)
	}
	if a.Snapshot().Box.Items[0].Seen {
		t.Fatal("prefetch marked message read")
	}
	original := a.Snapshot().Box
	items, e := client.List(t.Context(), original.Account, "INBOX", 0, 1)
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
	waitCached(1)
	uitest.Wait(t, tt, "queued operation settles", func() bool {
		frame := a.Snapshot()
		return frame.QueuePending == 0 && frame.QueueFailed == 0
	})
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	// Close both server and database, then start a fresh UI with no network.
	a.close()
	srv.Close()
	a, tt = openInbox(t, dir, ac, client, false)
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
	waitCached(1)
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
	dir := t.TempDir()
	ac := account.Account{ID: "local", Name: "Local", Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	client := loopbackClient(ac, srv.Roots)
	a, tt := openInbox(t, dir, ac, client, false)

	uitest.Wait(t, tt, "initial sync", func() bool {
		return len(a.Snapshot().Box.Items) == 2 && a.Snapshot().Box.Items[0].Cached && a.Snapshot().Box.Items[1].Cached
	})
	uitest.Wait(t, tt, "initial previews", func() bool { return tt.HasText("Local message") && tt.HasText("Other body") })

	// Another client adds a message, reads Project and moves Second away
	// while this window is open.

	items, err := client.List(t.Context(), ac, "INBOX", 0, 100)
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	bySubject := map[string]mail.Summary{}
	for _, s := range items {
		bySubject[s.Subject] = s
	}
	if err = client.SetSeen(t.Context(), ac, "INBOX", bySubject["Project"], true); err != nil {
		t.Fatal(err)
	}
	if err = client.Move(t.Context(), ac, "INBOX", bySubject["Second"], "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Append("INBOX", strings.NewReader("From: fresh@example.org\r\nSubject: Fresh\r\nContent-Type: text/plain\r\n\r\nFresh body"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	list, ok := tt.Find("邮件列表")
	if !ok || tt.HasExactText("刷新") {
		t.Fatal(tt.Texts())
	}
	tt.Scroll(list.Center(), 0, -40)
	uitest.Wait(t, tt, "incremental refresh", func() bool {
		b := a.Snapshot().Box
		if len(b.Items) != 2 || b.Items[0].Subject != "Fresh" || b.Items[1].Subject != "Project" {
			return false
		}
		return b.Items[1].Seen && b.Items[1].Cached && b.Items[1].Preview == "Local message" && b.Items[0].Cached && b.Items[0].Preview == "Fresh body"
	})
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "cached body still opens", func() bool { return tt.HasText("Local message") })
	if len(a.Snapshot().Box.Items) != 2 || !a.Snapshot().Box.Items[0].Cached || !a.Snapshot().Box.Items[1].Cached {
		t.Fatal(tt.Texts())
	}
	uitest.CheckClean(t, tt)
}

func TestRestartRestoresCachedPagesAcrossFolders(t *testing.T) {
	dir := t.TempDir()
	ac := account.Account{ID: "local", Email: "user@example.org"}
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	for folder, count := range map[string]int{"INBOX": 150, "Archive": 211} {
		for end := count; end > 0; end -= 100 {
			page := storage.Page{Folders: []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true}, {Name: "Trash", Selectable: true}}, More: end > 100 || folder == "Archive"}
			for i := end; i > max(0, end-100); i-- {
				page.Items = append(page.Items, mail.Summary{UID: mail.LocalID(i), Validity: 3, Subject: fmt.Sprintf("%s %d", folder, i)})
			}
			if err := disk.StorePage(t.Context(), ac, folder, page, end == count); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	a, tt := openInbox(t, dir, ac, mc.Client{Secrets: testutil.Secrets{}}, true)
	check := func(folder string, count int, more bool) {
		uitest.Wait(t, tt, folder, func() bool {
			b := a.Snapshot().Box
			return b.Folder == folder && len(b.Items) == count && b.Items[count-1].UID == 1 && b.More == more && !tt.HasText("已加载 "+fmt.Sprint(count)+" 封")
		})
	}
	check("INBOX", 150, false)
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err)
	}
	check("Archive", 211, true)
	uitest.CheckClean(t, tt)
}
