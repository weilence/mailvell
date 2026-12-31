package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func rawPlainMessage(subject, body string) []byte {
	return []byte("From: sender@example.org\r\nTo: user@example.org\r\nSubject: " + subject + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body)
}

func hasTextPart(tt *ui.Tester, part string) bool {
	return strings.Contains(strings.Join(tt.Texts(), "\n"), part)
}

func searchFolders() []mail.Folder {
	return []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true}, {Name: "Trash", Selectable: true}}
}

func searchTestApp(t *testing.T, ac account.Account, folders []mail.Folder, disk *storage.Cache) *app {
	t.Helper()
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []account.Account{ac}})
	a.disk = disk
	a.directories[ac.ID] = folders
	page, err := disk.Load(t.Context(), ac, "INBOX", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: folders, Items: page.Items, More: page.More})
	return a
}

func settleFrames(tt *ui.Tester) {
	for i := 0; i < 4; i++ {
		runtime.Gosched()
		tt.Frame()
	}
}

func TestSearchThroughViewOffline(t *testing.T) {
	ctx := t.Context()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			conn.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	ac := account.Account{ID: "local", Name: "Local", Email: "user@example.org",
		Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	folders := searchFolders()
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	all := []mail.Summary{}
	for uid := 102; uid >= 1; uid-- {
		s := mail.Summary{UID: mail.LocalID(uid), Validity: 7, Subject: fmt.Sprintf("周报 %03d", uid),
			From: "sender@example.org", To: "user@example.org", Date: now.Add(-time.Duration(102-uid) * time.Hour), Seen: uid == 102}
		switch uid {
		case 2:
			s.Subject, s.From, s.To, s.Cc = "旧页 Alpha 计划", "Old Person <old@example.org>", "archive@example.org", "copy@example.org"
		case 1:
			s.Subject, s.From = "旧页 Beta 正文", "Old Person <old@example.org>"
		case 102:
			s.Subject = "最新邮件 102"
		}
		all = append(all, s)
	}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Folders: folders, Items: all[:100], More: true}, true); err != nil {
		t.Fatal(err)
	}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Items: all[100:], More: false}, false); err != nil {
		t.Fatal(err)
	}
	if err = disk.PutBody(ctx, ac, "INBOX", all[0], rawPlainMessage("最新邮件 102", "最新邮件正文")); err != nil {
		t.Fatal(err)
	}
	if err = disk.PutBody(ctx, ac, "INBOX", all[100], rawPlainMessage("旧页 Alpha 计划", "旧页第二封正文")); err != nil {
		t.Fatal(err)
	}
	if err = disk.PutBody(ctx, ac, "INBOX", all[101], rawPlainMessage("旧页 Beta 正文", "离线可读的古老正文 UniqueBodyWord")); err != nil {
		t.Fatal(err)
	}
	archive := mail.Summary{UID: 55, Validity: 9, Subject: "归档目标", From: "archivist@example.org", To: "user@example.org"}
	if err = disk.StorePage(ctx, ac, "Archive", storage.Page{Folders: folders, Items: []mail.Summary{archive}}, true); err != nil {
		t.Fatal(err)
	}

	a := searchTestApp(t, ac, folders, disk)
	defer closeOfflineApp(a)
	tt := ui.NewTester(a.view, 1200, 750)
	chosen := key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 102}
	if err := tt.Click("最新邮件 102"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "cached message opens locally", func() bool {
		m := a.Message.Peek()
		return a.Chosen.Peek() == chosen && m != nil && m.Body == "最新邮件正文" && len(a.Box.Peek().Items) == 100
	})
	if dials.Load() != 0 {
		t.Fatalf("opening a cached read message touched the network: %d", dials.Load())
	}

	tt.Scroll(ui.Point{X: 250, Y: 450}, 0, 140)
	tt.Frame()
	scrolled := a.ListScroll.Y()
	if scrolled <= 0 {
		t.Fatalf("loaded list did not scroll: %v", scrolled)
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("旧页 Alpha")
	waitUI(t, tt, "search result outside the loaded page", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && len(sv.Items) == 1 && sv.Items[0].UID == 2 && tt.HasText("旧页 Alpha 计划")
	})
	if !tt.HasText("找到 1 封 · 搜索范围：当前文件夹已缓存的 102 封邮件") {
		t.Fatal(tt.Texts())
	}
	if a.Chosen.Peek() != chosen || a.Message.Peek() == nil || a.Message.Peek().Body != "最新邮件正文" || len(a.Box.Peek().Items) != 100 {
		t.Fatalf("search changed the loaded page, selection or reader: chosen=%v items=%d", a.Chosen.Peek(), len(a.Box.Peek().Items))
	}
	if dials.Load() != 0 {
		t.Fatalf("searching reached the network: %d", dials.Load())
	}
	if ops, err := a.disk.Operations(ctx); err != nil || len(ops) != 0 {
		t.Fatalf("search queued operations: %+v %v", ops, err)
	}
	if a.ListScroll.Y() != scrolled {
		t.Fatalf("loaded list scroll changed during search: %v -> %v", scrolled, a.ListScroll.Y())
	}

	// Select a hit that was never in the loaded page and open its cached body.
	if err := tt.Click("旧页 Alpha 计划"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	hit := key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 2}
	waitUI(t, tt, "old hit opens offline and queues seen", func() bool {
		m := a.Message.Peek()
		sv := a.Search.Peek()
		ops, _ := a.disk.Operations(ctx)
		return a.Chosen.Peek() == hit && m != nil && m.Body == "旧页第二封正文" && len(ops) == 1 &&
			ops[0].Action == storage.ActionSeen && ops[0].UID == 2 && ops[0].Folder == "INBOX" &&
			a.QueuePending.Peek() == 1 && !a.Locked.Peek() && sv != nil && len(sv.Items) == 1 && sv.Items[0].Seen &&
			len(a.Box.Peek().Items) == 100
	})

	// Clearing the query restores the loaded page, selection, reader and scroll.
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clearing query restores the loaded list", func() bool {
		return a.Search.Peek() == nil && a.Query.Peek() == "" && tt.HasText("周报 101") &&
			a.Chosen.Peek() == hit && a.ListScroll.Y() == scrolled
	})
	tt.Frame()
	if m := a.Message.Peek(); m == nil || m.Body != "旧页第二封正文" {
		t.Fatal("clearing search lost the open reader", m)
	}
	if len(a.Box.Peek().Items) != 100 || a.Box.Peek().Items[0].UID != 102 || a.ListScroll.Y() != scrolled {
		t.Fatalf("loaded page or scroll not restored: %d items, scroll %v want %v", len(a.Box.Peek().Items), a.ListScroll.Y(), scrolled)
	}

	// Opening the unread hit above wakes the seen queue. Wait for its
	// loopback attempt to finish before measuring traffic from the query.
	waitUI(t, tt, "seen replay finished offline", func() bool {
		return dials.Load() > 0 && a.QueueWait.Peek() != ""
	})
	// Body search finds the older cached message without touching the network.
	before := dials.Load()
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("uniquebodyword")
	waitUI(t, tt, "body search finds cached old message", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && len(sv.Items) == 1 && sv.Items[0].UID == 1 && sv.Items[0].Seen == false && tt.HasText("旧页 Beta 正文")
	})
	if dials.Load() != before {
		t.Fatalf("body search reached the network: %d -> %d", before, dials.Load())
	}
	if ops, err := a.disk.Operations(ctx); err != nil || len(ops) != 1 || ops[0].UID != 2 {
		t.Fatalf("body search queued operations: %+v %v", ops, err)
	}
	if a.Chosen.Peek() != hit || len(a.Box.Peek().Items) != 100 {
		t.Fatal("body search changed selection or the loaded page")
	}

	// No results and empty folders have distinct wording and counts.
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clear body query", func() bool { return a.Search.Peek() == nil })
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("不存在的查询词")
	waitUI(t, tt, "no-match state", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && sv.Total == 0 && tt.HasText("没有匹配的邮件") &&
			hasTextPart(tt, "没有找到匹配项 · 已搜索当前文件夹已缓存的 102 封邮件") &&
			hasTextPart(tt, "范围：当前文件夹已缓存的 102 封邮件")
	})

	// Switching folders cancels the query and never shows INBOX hits in Archive.
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clear no-match query", func() bool { return a.Search.Peek() == nil })
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("旧页 Alpha")
	waitUI(t, tt, "query before folder switch", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && len(sv.Items) == 1 && tt.HasText("旧页 Alpha 计划")
	})
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "folder switch clears search", func() bool {
		b := a.Box.Peek()
		return b.Folder == "Archive" && a.Query.Peek() == "" && a.Search.Peek() == nil && len(b.Items) == 1 && tt.HasText("归档目标")
	})
	if tt.HasText("旧页 Alpha 计划") {
		t.Fatal("INBOX hit leaked into Archive", tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("旧页 Alpha")
	waitUI(t, tt, "search is confined to the current folder", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && sv.Total == 0 && sv.Cached == 1 && tt.HasText("没有匹配的邮件") &&
			hasTextPart(tt, "已搜索当前文件夹已缓存的 1 封邮件")
	})

	if err := tt.Click("已删除"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "empty folder opens", func() bool {
		b := a.Box.Peek()
		return b.Folder == "Trash" && len(b.Items) == 0 && a.Query.Peek() == "" && a.Search.Peek() == nil
	})
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("旧页")
	waitUI(t, tt, "empty folder search state", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && sv.Total == 0 && sv.Cached == 0 && tt.HasText("当前文件夹没有已缓存邮件") &&
			hasTextPart(tt, "当前文件夹没有已缓存邮件 · 仅可搜索已缓存内容")
	})
	checkClean(t, tt)
}

func TestSearchAsyncOrderingAndFallbackStates(t *testing.T) {
	ctx := t.Context()
	ac := account.Account{ID: "local", Email: "user@example.org", Incoming: account.Endpoint{Host: "127.0.0.1", Port: "1", Username: "user", Security: "TLS"}}
	folders := searchFolders()
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	items := []mail.Summary{
		{UID: 3, Validity: 4, Subject: "Alpha 最新", From: "Alice <alice@example.org>", To: "user@example.org"},
		{UID: 2, Validity: 4, Subject: "Beta 中间", From: "Bob <bob@example.org>", To: "user@example.org"},
		{UID: 1, Validity: 4, Subject: "Alpha 旧", From: "Alice <alice@example.org>", To: "user@example.org"},
	}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Folders: folders, Items: items}, true); err != nil {
		t.Fatal(err)
	}
	a := searchTestApp(t, ac, folders, disk)
	defer closeOfflineApp(a)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	finished := make(chan struct{}, 1)
	a.searchCache = func(ctx context.Context, ac account.Account, folder, query string, limit int) (storage.SearchResult, error) {
		if query == "a" {
			started <- struct{}{}
			<-release
			result, err := disk.Search(ctx, ac, folder, query, limit)
			finished <- struct{}{}
			return result, err
		}
		return disk.Search(ctx, ac, folder, query, limit)
	}
	tt := ui.NewTester(a.view, 1200, 750)
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("a")
	waitUI(t, tt, "search shows loading state", func() bool {
		sv := a.Search.Peek()
		return sv != nil && sv.Loading && tt.HasText("正在搜索已缓存邮件…") && hasTextPart(tt, "正在搜索当前文件夹的已缓存邮件…")
	})
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("blocked query never started", tt.Texts())
	}
	// The newer query finishes while the older one is still running.
	tt.Type("lpha")
	waitUI(t, tt, "newest query results arrive", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && sv.Query == "alpha" && len(sv.Items) == 2 &&
			tt.HasText("Alpha 最新") && tt.HasText("Alpha 旧")
	})
	if tt.HasText("Beta 中间") {
		t.Fatal("over-broad result shown for the newer query", tt.Texts())
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(4 * time.Second):
		t.Fatal("blocked query never returned")
	}
	settleFrames(tt)
	sv := a.Search.Peek()
	if sv == nil || sv.Query != "alpha" || sv.Loading || len(sv.Items) != 2 || tt.HasText("Beta 中间") {
		t.Fatalf("stale result replaced the newer query: %+v", sv)
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clear alpha query", func() bool { return a.Search.Peek() == nil && tt.HasText("Beta 中间") })

	// A database failure falls back to the loaded summaries and says so.
	a.searchCache = func(context.Context, account.Account, string, string, int) (storage.SearchResult, error) {
		return storage.SearchResult{}, errors.New("sqlite 测试故障")
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("alpha")
	waitUI(t, tt, "query failure falls back to loaded summaries", func() bool {
		sv := a.Search.Peek()
		return sv != nil && sv.Fallback && sv.Problem == "sqlite 测试故障" && len(sv.Items) == 2 &&
			tt.HasText("Alpha 最新") && hasTextPart(tt, "找到 2 封（本地缓存不可用，仅搜索已加载的 3 封摘要）")
	})
	if tt.HasText("Beta 中间") {
		t.Fatal("fallback ignored the query", tt.Texts())
	}
	tt.Type("zzz")
	waitUI(t, tt, "fallback no-match state", func() bool {
		sv := a.Search.Peek()
		return sv != nil && sv.Fallback && len(sv.Items) == 0 && tt.HasText("本地缓存不可用，已加载的摘要中没有匹配项") &&
			hasTextPart(tt, "本地缓存不可用，仅搜索已加载的 3 封摘要，没有匹配项")
	})
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clear fallback query", func() bool { return a.Search.Peek() == nil && tt.HasText("Beta 中间") })

	// A result for the folder left behind must not appear after the switch.
	betaStarted := make(chan struct{}, 1)
	betaRelease := make(chan struct{})
	betaFinished := make(chan struct{}, 1)
	a.searchCache = func(ctx context.Context, ac account.Account, folder, query string, limit int) (storage.SearchResult, error) {
		if query == "beta" {
			betaStarted <- struct{}{}
			<-betaRelease
			result, err := disk.Search(ctx, ac, folder, query, limit)
			betaFinished <- struct{}{}
			return result, err
		}
		return disk.Search(ctx, ac, folder, query, limit)
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("beta")
	waitUI(t, tt, "blocked folder query", func() bool {
		sv := a.Search.Peek()
		return sv != nil && sv.Loading
	})
	select {
	case <-betaStarted:
	case <-time.After(4 * time.Second):
		t.Fatal("folder query never started")
	}
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "folder switch clears query and results", func() bool {
		return a.Box.Peek().Folder == "Archive" && a.Query.Peek() == "" && a.Search.Peek() == nil && !tt.HasText("Beta 中间")
	})
	close(betaRelease)
	select {
	case <-betaFinished:
	case <-time.After(4 * time.Second):
		t.Fatal("folder query never returned")
	}
	settleFrames(tt)
	if a.Search.Peek() != nil || a.Box.Peek().Folder != "Archive" || tt.HasText("Beta 中间") || tt.HasText("Alpha 最新") {
		t.Fatalf("stale folder result leaked: %+v %v", a.Search.Peek(), tt.Texts())
	}
	checkClean(t, tt)
}

func TestSearchResultMutationsOffline(t *testing.T) {
	ctx := t.Context()
	ac := account.Account{ID: "local", Email: "user@example.org", Incoming: account.Endpoint{Host: "127.0.0.1", Port: "1", Username: "user", Security: "TLS"}}
	folders := searchFolders()
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	items := []mail.Summary{
		{UID: 5, Validity: 7, Subject: "Project 报表", From: "a@example.org", To: "user@example.org", Seen: true},
		{UID: 4, Validity: 7, Subject: "Second 报表", From: "b@example.org", To: "user@example.org", Seen: true},
		{UID: 3, Validity: 7, Subject: "Third 报表", From: "c@example.org", To: "user@example.org"},
		{UID: 2, Validity: 7, Subject: "Fourth 报表", From: "d@example.org", To: "user@example.org"},
		{UID: 1, Validity: 7, Subject: "Other 邮件", From: "e@example.org", To: "user@example.org", Seen: true},
	}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Folders: folders, Items: items}, true); err != nil {
		t.Fatal(err)
	}
	for _, s := range items[:4] {
		if err = disk.PutBody(ctx, ac, "INBOX", s, rawPlainMessage(s.Subject, "正文 "+s.Subject)); err != nil {
			t.Fatal(err)
		}
	}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []account.Account{ac}})
	h := installTestWindows(t, a)
	a.disk = disk
	a.directories[ac.ID] = folders
	// Only the newest message is loaded; every other result comes from cache.
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: folders, Items: items[:1], More: true})
	defer closeOfflineApp(a)
	tt := ui.NewTester(a.view, 1200, 750)
	tt.SetSystemMenus(true)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	ops := func() []storage.Operation {
		t.Helper()
		out, err := a.disk.Operations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	click("搜索已缓存邮件")
	tt.Type("报表")
	waitUI(t, tt, "search results before mutations", func() bool {
		sv := a.Search.Peek()
		if sv == nil || sv.Loading || len(sv.Items) != 4 || sv.Total != 4 || sv.Cached != 5 {
			return false
		}
		for i, uid := range []mail.LocalID{5, 4, 3, 2} {
			if sv.Items[i].UID != uid {
				return false
			}
		}
		return hasTextPart(tt, "找到 4 封 · 搜索范围：当前文件夹已缓存的 5 封邮件")
	})

	// Opening an unloaded unread hit reads the cached body and queues seen.
	click("Third 报表")
	waitUI(t, tt, "unloaded unread hit opens and queues seen", func() bool {
		got := ops()
		m := a.Message.Peek()
		sv := a.Search.Peek()
		return a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 3}) && m != nil && m.Body == "正文 Third 报表" &&
			len(got) == 1 && got[0].Action == storage.ActionSeen && got[0].UID == 3 && got[0].Target == "true" &&
			a.QueuePending.Peek() == 1 && !a.Locked.Peek() && sv.Items[2].Seen && len(a.Box.Peek().Items) == 1
	})

	// The reader toolbar toggles the flag on the search hit.
	click("标为未读")
	waitUI(t, tt, "toolbar marks the hit unread", func() bool {
		got := ops()
		sv := a.Search.Peek()
		m := a.Message.Peek()
		return len(got) == 2 && got[1].Action == storage.ActionSeen && got[1].UID == 3 && got[1].Target == "false" &&
			!sv.Items[2].Seen && m != nil && !m.Summary.Seen && tt.HasText("标为已读") && a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 3})
	})

	// A context-menu action targets the right-clicked hit, not the selection.
	rect, ok := tt.Find("Fourth 报表")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.RightClickAt(rect.Center())
	if err := tt.ChooseMenuItem("标为已读"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	waitUI(t, tt, "context menu marks the searched hit read", func() bool {
		got := ops()
		sv := a.Search.Peek()
		m := a.Message.Peek()
		return len(got) == 3 && got[2].Action == storage.ActionSeen && got[2].UID == 2 && got[2].Target == "true" &&
			sv.Items[3].Seen && a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 3}) && m != nil && m.Body == "正文 Third 报表"
	})

	// Move the selected unloaded hit to Archive.
	click("移动到")
	if err := tt.ChooseMenuItem("归档"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	waitUI(t, tt, "moving a searched hit updates results and cache", func() bool {
		got := ops()
		sv := a.Search.Peek()
		page, err := a.disk.Load(ctx, ac, "INBOX", 0, 100)
		return len(got) == 4 && got[3].Action == storage.ActionMove && got[3].UID == 3 && got[3].Target == "Archive" &&
			sv.Total == 3 && sv.Cached == 4 && len(sv.Items) == 3 && sv.Items[0].UID == 5 && sv.Items[1].UID == 4 && sv.Items[2].UID == 2 &&
			a.Chosen.Peek().UID == 0 && a.Message.Peek() == nil && err == nil && len(page.Items) == 4 &&
			!tt.HasText("Third 报表") && hasTextPart(tt, "找到 3 封 · 搜索范围：当前文件夹已缓存的 4 封邮件")
	})

	// Archive the only loaded result through the reader toolbar.
	click("Project 报表")
	waitUI(t, tt, "loaded result opens", func() bool {
		m := a.Message.Peek()
		return a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 5}) && m != nil && m.Body == "正文 Project 报表" && len(ops()) == 4
	})
	click("归档邮件")
	waitUI(t, tt, "archiving a searched hit updates the loaded page", func() bool {
		got := ops()
		sv := a.Search.Peek()
		return len(got) == 5 && got[4].Action == storage.ActionMove && got[4].UID == 5 && got[4].Target == "Archive" &&
			sv.Total == 2 && sv.Cached == 3 && len(sv.Items) == 2 && sv.Items[0].UID == 4 && sv.Items[1].UID == 2 &&
			a.Chosen.Peek().UID == 0 && a.Message.Peek() == nil && len(a.Box.Peek().Items) == 0 && !tt.HasText("Project 报表")
	})

	// Delete another unloaded hit from its context menu.
	rect, ok = tt.Find("Fourth 报表")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.RightClickAt(rect.Center())
	if err := tt.ChooseMenuItem("移至废纸篓"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	waitUI(t, tt, "deleting an unloaded search hit updates results", func() bool {
		got := ops()
		sv := a.Search.Peek()
		return len(got) == 6 && got[5].Action == storage.ActionMove && got[5].UID == 2 && got[5].Target == "Trash" &&
			sv.Total == 1 && sv.Cached == 2 && len(sv.Items) == 1 && sv.Items[0].UID == 4 && a.Chosen.Peek().UID == 0 && !tt.HasText("Fourth 报表")
	})

	// A reply is its own compose window: archiving the search hit in the main
	// window is not blocked by the unsent reply, and discarding the reply
	// window does not undo or duplicate the queued move.
	click("Second 报表")
	waitUI(t, tt, "unloaded hit opens for a reply", func() bool {
		m := a.Message.Peek()
		return a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 7, UID: 4}) && m != nil && m.Body == "正文 Second 报表" && len(ops()) == 6
	})
	click("回复")
	replyWin := h.last()
	rt := h.lastTester()
	clickRT := func(label string) {
		t.Helper()
		if err := rt.Click(label); err != nil {
			t.Fatal(err, rt.Texts())
		}
	}
	clickRT("正文")
	rt.Type("草稿约束测试")
	click("归档邮件")
	if tt.HasText("放弃未发送的回复？") || replyWin.IsDestroyed() {
		t.Fatal("main archive must not affect or be blocked by the reply window", tt.Texts())
	}
	waitUI(t, tt, "archiving the search hit is independent of the reply", func() bool {
		got := ops()
		sv := a.Search.Peek()
		page, err := a.disk.Load(ctx, ac, "INBOX", 0, 100)
		return len(got) == 7 && got[6].Action == storage.ActionMove && got[6].UID == 4 && got[6].Target == "Archive" &&
			sv.Total == 0 && sv.Cached == 1 && len(sv.Items) == 0 &&
			a.Chosen.Peek().UID == 0 && a.Message.Peek() == nil && err == nil && len(page.Items) == 1 && page.Items[0].UID == 1 &&
			tt.HasText("没有匹配的邮件") && hasTextPart(tt, "没有找到匹配项 · 已搜索当前文件夹已缓存的 1 封邮件") &&
			a.QueuePending.Peek() == 7 && !a.Locked.Peek()
	})
	if !rt.HasText("草稿约束测试") {
		t.Fatal("reply window lost its draft after the main window moved the original", rt.Texts())
	}
	replyWin.Close()
	rt.Frame()
	rt.Frame()
	clickRT("放弃并关闭")
	waitUI(t, tt, "discarding the reply window", func() bool {
		return replyWin.IsDestroyed() && len(a.composers) == 0
	})

	want := []struct {
		uid    mail.LocalID
		action string
		target string
	}{
		{3, storage.ActionSeen, "true"},
		{3, storage.ActionSeen, "false"},
		{2, storage.ActionSeen, "true"},
		{3, storage.ActionMove, "Archive"},
		{5, storage.ActionMove, "Archive"},
		{2, storage.ActionMove, "Trash"},
		{4, storage.ActionMove, "Archive"},
	}
	got := ops()
	if len(got) != len(want) {
		t.Fatalf("queued operations: %+v", got)
	}
	for i, w := range want {
		if got[i].UID != w.uid || got[i].Action != w.action || got[i].Target != w.target ||
			got[i].Folder != "INBOX" || got[i].AccountID != ac.ID || got[i].Scope != storage.Scope(ac) || got[i].Failed {
			t.Fatalf("operation %d wrong: %+v want %+v", i, got[i], w)
		}
	}

	// Clearing the query restores the loaded page; everything loaded was moved.
	click("搜索已缓存邮件")
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clearing restores the now-empty loaded page", func() bool {
		return a.Search.Peek() == nil && a.Query.Peek() == "" && len(a.Box.Peek().Items) == 0 && tt.HasText("当前文件夹为空")
	})
	checkClean(t, tt)
}

func TestSearchUncachedBodyUsesOnDemandRead(t *testing.T) {
	ctx := t.Context()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			conn.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	ac := account.Account{ID: "local", Email: "user@example.org", Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	folders := searchFolders()
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	summary := mail.Summary{UID: 7, Validity: 3, Subject: "NoBody 独特主题", From: "a@example.org", To: "user@example.org"}
	if err = disk.StorePage(ctx, ac, "INBOX", storage.Page{Folders: folders, Items: []mail.Summary{summary}}, true); err != nil {
		t.Fatal(err)
	}
	a := searchTestApp(t, ac, folders, disk)
	defer closeOfflineApp(a)
	tt := ui.NewTester(a.view, 1200, 750)
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("nobody")
	waitUI(t, tt, "summary hit without a cached body", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && len(sv.Items) == 1 && sv.Items[0].UID == 7 && !sv.Items[0].Cached && tt.HasText("NoBody 独特主题")
	})
	if dials.Load() != 0 {
		t.Fatalf("search downloaded a body: %d", dials.Load())
	}
	if ops, err := a.disk.Operations(ctx); err != nil || len(ops) != 0 {
		t.Fatalf("search queued operations: %+v %v", ops, err)
	}
	if err := tt.Click("NoBody 独特主题"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "uncached body uses the on-demand read and reports failure", func() bool {
		cards := a.views.HeadlessCards()
		ops, _ := a.disk.Operations(ctx)
		return a.Chosen.Peek() == (key{Box: ac.ID, Folder: "INBOX", Validity: 3, UID: 7}) && a.Message.Peek() == nil && len(ops) == 0 &&
			!a.Locked.Peek() && dials.Load() > 0 && strings.HasPrefix(a.Status.Peek(), "读取邮件失败") &&
			strings.Contains(a.Status.Peek(), "本地无可用正文") && len(cards) == 1 && cards[0].Retry
	})
	sv := a.Search.Peek()
	if sv == nil || len(sv.Items) != 1 || sv.Items[0].Seen || a.Box.Peek().Items[0].Seen {
		t.Fatal("failed on-demand read changed the seen state", sv)
	}
	checkClean(t, tt)
}

func TestSearchFallbackWithoutCache(t *testing.T) {
	ac := account.Account{ID: "local", Email: "user@example.org", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user", Security: "TLS"}}
	folders := []mail.Folder{{Name: "INBOX", Selectable: true}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: folders, Items: []mail.Summary{
		{UID: 2, Validity: 1, Subject: "Alpha 计划", From: "Alice <alice@example.org>", To: "user@example.org", Cc: "team@example.org", Preview: "正文摘要专用词"},
		{UID: 1, Validity: 1, Subject: "Beta 备忘", From: "bob@example.org", To: "user@example.org"},
	}})
	a.diskFailure = true
	tt := ui.NewTester(a.view, 1200, 750)
	if !tt.HasText("本地缓存异常") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("TEAM@EXAMPLE")
	if !tt.HasText("Alpha 计划") || tt.HasText("Beta 备忘") ||
		!hasTextPart(tt, "找到 1 封（本地缓存不可用，仅搜索已加载的 2 封摘要）") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Search.Peek() != nil || !tt.HasText("Beta 备忘") || !tt.HasText("Alpha 计划") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("正文摘要专用词")
	if a.Search.Peek() == nil || !tt.HasText("本地缓存不可用，已加载的摘要中没有匹配项") ||
		!hasTextPart(tt, "本地缓存不可用，仅搜索已加载的 2 封摘要，没有匹配项") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.Search.Peek() != nil || !tt.HasText("Beta 备忘") {
		t.Fatal(tt.Texts())
	}
	checkClean(t, tt)
}

func TestSearchTruncationNotice(t *testing.T) {
	ac := account.Account{ID: "local", Email: "user@example.org", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user", Security: "TLS"}}
	folders := []mail.Folder{{Name: "INBOX", Selectable: true}}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	a.disk = disk
	a.directories[ac.ID] = folders
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: folders})
	defer closeOfflineApp(a)
	a.searchCache = func(_ context.Context, _ account.Account, _, _ string, limit int) (storage.SearchResult, error) {
		items := make([]mail.Summary, 0, limit)
		for i := 0; i < limit; i++ {
			items = append(items, mail.Summary{UID: mail.LocalID(500 - i), Validity: 1, Subject: fmt.Sprintf("命中 %03d", 500-i), From: "a@example.org", To: "user@example.org"})
		}
		return storage.SearchResult{Items: items, Total: 500, Cached: 1000, Truncated: true}, nil
	}
	tt := ui.NewTester(a.view, 1200, 750)
	if !tt.HasText("当前文件夹为空") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Type("命中")
	waitUI(t, tt, "truncated results shown", func() bool {
		sv := a.Search.Peek()
		return sv != nil && !sv.Loading && sv.Truncated && len(sv.Items) == storage.SearchLimit && tt.HasText("命中 500") &&
			hasTextPart(tt, "找到 500 封，显示最新 200 封（已截断，最多显示 200 封） · 当前文件夹已缓存 1000 封")
	})
	if err := tt.Click("搜索已缓存邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitUI(t, tt, "clearing restores the empty folder state", func() bool {
		return a.Search.Peek() == nil && tt.HasText("当前文件夹为空")
	})
	checkClean(t, tt)
}

func TestSearchAppliedFilters(t *testing.T) {
	ac := account.Account{ID: "work", Email: "work@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{
		{UID: 1, Validity: 1, Subject: "清单", From: "Ada", HasAttachments: true},
		{UID: 2, Validity: 1, Subject: "清单", From: "Ada", Seen: true},
		{UID: 3, Validity: 1, Subject: "清单", From: "Bob"},
	}})
	tt := ui.NewTester(a.view, 1280, 820)
	defer tt.Close()
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Advance(time.Second)
	if r, ok := tt.Find("搜索已缓存邮件"); !ok || r.W < 350 {
		t.Fatal("search did not expand", r)
	}
	click("筛选邮件")
	click("未读")
	click("筛选发件人")
	tt.Type("Ada")
	if a.Search.Peek() != nil {
		t.Fatal("unapplied filters ran")
	}
	click("应用筛选")
	if sv := a.Search.Peek(); sv == nil || sv.Total != 1 || sv.Items[0].UID != 1 {
		t.Fatal(sv, tt.Texts())
	}
	click("移除未读")
	if sv := a.Search.Peek(); sv == nil || sv.Total != 2 {
		t.Fatal(sv)
	}
	click("移除发件人 Ada")
	if a.Search.Peek() != nil {
		t.Fatal("clearing filters did not restore inbox")
	}
	checkClean(t, tt)
}
