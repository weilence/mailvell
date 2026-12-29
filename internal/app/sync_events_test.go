package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

func TestLoadMoreFailureShowsRetryAndClearsOnSuccess(t *testing.T) {
	ac := account.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	defer a.stopSync()
	first := mail.Summary{UID: 2, Validity: 1, Subject: "最新一封"}
	a.Box.Set(&view.Mailbox{
		Account: ac, Folder: "INBOX", More: true,
		Folders: []mail.Folder{{Name: "INBOX", Selectable: true}},
		Items:   []mail.Summary{first},
	})
	tt := ui.NewTester(a.view, 1200, 750)
	a.handleSyncEvent(mailsync.FolderErrorEvent{
		Account: ac, Folder: "INBOX", Err: errors.New("IMAP 断开"), LoadMore: true,
	})
	waitUI(t, tt, "older page failure appears", func() bool { return a.MoreError.Peek() == "IMAP 断开" })
	if a.MoreLoading.Peek() || !strings.Contains(a.Status.Peek(), "加载更早邮件失败 · IMAP 断开") {
		t.Fatal(a.MoreLoading.Peek(), a.MoreError.Peek(), a.Status.Peek())
	}
	if !tt.HasText("加载更早邮件失败 · IMAP 断开") {
		t.Fatal(tt.Texts())
	}
	if _, ok := tt.Find("重试加载"); !ok {
		t.Fatal("a failed older page should offer a retry", tt.Texts())
	}
	older := []mail.Summary{first, {UID: 1, Validity: 1, Subject: "更早的一封"}}
	a.handleSyncEvent(mailsync.FolderUpdateEvent{
		Account: ac, Folder: "INBOX", Items: older, More: true, LoadMore: true,
	})
	waitUI(t, tt, "older page applied", func() bool {
		b := a.Box.Peek()
		return !a.MoreLoading.Peek() && len(b.Items) == 2 && b.More && a.MoreError.Peek() == ""
	})
	if _, ok := tt.Find("重试加载"); ok || tt.HasText("正在加载更早邮件…") {
		t.Fatal("loading and retry prompts should clear after success", tt.Texts())
	}
	a.handleSyncEvent(mailsync.FolderErrorEvent{
		Account: ac, Folder: "INBOX", Err: errors.New("连接超时"), LoadMore: true,
	})
	waitUI(t, tt, "second failure appears", func() bool { return a.MoreError.Peek() == "连接超时" })
	// With the coordinator stopped, clicking retry only exercises the UI
	// request state and cannot reach a real server.
	a.syncs.Stop()
	if err := tt.Click("重试加载"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if !a.MoreLoading.Peek() || a.MoreError.Peek() != "" || !tt.HasText("正在加载更早邮件…") {
		t.Fatal(a.MoreLoading.Peek(), a.MoreError.Peek(), tt.Texts())
	}
	if _, ok := tt.Find("重试加载"); ok {
		t.Fatal("retry should give way to the loading prompt", tt.Texts())
	}
	checkClean(t, tt)
}

func TestRefreshIndicatorTracksCurrentRequest(t *testing.T) {
	ac := account.Account{ID: "test"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	defer a.stopSync()
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: []mail.Folder{
		{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true},
	}})
	tt := ui.NewTester(a.view, 1200, 750)
	const loading = "正在刷新邮件…"
	a.setStatus(statusSyncing, "正在同步…")
	a.handleSyncEvent(mailsync.FolderUnchangedEvent{Account: ac, Folder: "INBOX"})
	waitUI(t, tt, "unchanged folder finishes initial refresh", func() bool {
		return a.StatusKind.Peek() == statusSyncDone && tt.HasText("当前文件夹为空")
	})
	a.setStatus(statusSyncing, "同步…")
	a.RefreshRequest.Set(2)
	a.handleSyncEvent(mailsync.FolderUnchangedEvent{Account: ac, Folder: "INBOX"})
	tt.Frame()
	if a.StatusKind.Peek() != statusSyncing || a.RefreshRequest.Peek() != 2 {
		t.Fatal("background check dismissed manual refresh")
	}
	a.handleSyncEvent(mailsync.FolderUpdateEvent{Account: ac, Folder: "INBOX", RefreshID: 1})
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if a.RefreshRequest.Peek() != 2 || !tt.HasExactText(loading) {
		t.Fatal("an earlier pass cleared the current refresh", tt.Texts())
	}
	a.handleSyncEvent(mailsync.FolderErrorEvent{Account: ac, Folder: "INBOX", RefreshID: 2, Err: errors.New("IMAP 断开")})
	tt.Frame()
	tt.Advance(time.Second)
	if a.RefreshRequest.Peek() != 0 || tt.HasExactText(loading) || !tt.HasText("同步失败 · IMAP 断开") {
		t.Fatal("failed refresh should clear progress and report the error", tt.Texts())
	}
	// A cold destination can legitimately show its own initial refresh.
	a.cache[[2]string{ac.ID, "Archive"}] = &mailbox{Account: ac, Folder: "Archive"}
	a.RefreshRequest.Set(3)
	tt.Frame()
	if err := tt.Click("归档"); err != nil || a.RefreshRequest.Peek() != 0 || tt.HasExactText(loading) || a.Box.Peek().Folder != "Archive" {
		t.Fatal("folder switch should clear progress", err, tt.Texts())
	}
	checkClean(t, tt)
}

func TestUnreadBadgesDuringRefresh(t *testing.T) {
	ac := account.Account{ID: "test", Name: "测试账户"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{ac}})
	defer a.stopSync()
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	a.applyFolders(ac, []mail.Folder{
		{Name: "INBOX", Selectable: true, CountKnown: true, Unseen: 37},
		{Name: "Archive", Selectable: true, CountKnown: true, Unseen: 42},
	})
	tt := ui.NewTester(a.view, 1200, 750)
	defer tt.Close()
	a.RefreshRequest.Set(1)
	incoming := []mail.Folder{{Name: "Archive", Selectable: true}, {Name: "INBOX", Selectable: true}}
	a.handleSyncEvent(mailsync.FoldersEvent{Account: ac, Folders: incoming})
	tt.Frame()
	if !tt.HasExactText("37") || !tt.HasExactText("42") || !tt.HasExactText("正在刷新邮件…") || incoming[0].CountKnown {
		t.Fatal("directory refresh dropped badges or modified worker snapshot", tt.Texts())
	}
	a.handleSyncEvent(mailsync.UnreadEvent{Account: ac, Counts: map[string]uint32{"Archive": 0}})
	tt.Frame()
	if !tt.HasExactText("37") || tt.HasExactText("42") {
		t.Fatal("partial count update", tt.Texts())
	}
	a.handleSyncEvent(mailsync.FolderUpdateEvent{Account: ac, Folder: "INBOX", RefreshID: 1, Items: []mail.Summary{{UID: 1, Subject: "新邮件"}}})
	tt.Frame()
	tt.Advance(time.Second)
	if tt.HasExactText("37") || !tt.HasExactText("1") || tt.HasExactText("正在刷新邮件…") {
		t.Fatal("refresh completion", tt.Texts())
	}
	checkClean(t, tt)
}
