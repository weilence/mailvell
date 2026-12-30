package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func TestThreadThroughInbox(t *testing.T) {
	first := imapmock.NewMessage("Planning", "Original planning message")
	first.MessageID = "<first@example.org>"
	first.InReplyTo = "<missing-a@example.org>"
	first.References = "<discussion@example.org> <missing-a@example.org>"
	unrelated := imapmock.NewMessage("Separate planning", "Unrelated planning message")
	unrelated.MessageID = "<unrelated@example.org>"
	reply := imapmock.NewMessage("Re: Planning", "The planning reply")
	reply.MessageID = "<reply@example.org>"
	reply.InReplyTo = "<missing-b@example.org>"
	reply.References = "<discussion@example.org> <missing-b@example.org>"
	env := newSyncEnv(t, []string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": {first, unrelated, reply}}, mockPolicy())
	tt := env.tt
	listShows := func(label string) bool {
		_, ok := tt.AccessNamed(label)
		return ok
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	uitest.Wait(t, tt, "thread indexed", func() bool {
		return len(env.app.Snapshot().Box.Items) == 3 && tt.HasExactText("2")
	})
	items := env.app.Snapshot().Box.Items
	header := items[0].From + " Re: Planning，线程 2 封，2 封未读"
	original := items[2].From + " Planning"
	if !listShows(header) || listShows(original) || !tt.HasExactText("Separate planning") {
		t.Fatal("only related messages should share a middle-list row", tt.Texts())
	}
	firstKey := env.app.Snapshot().Box.Key(items[2])
	click(header)
	uitest.Wait(t, tt, "first unread opens and newer body is cached", func() bool {
		snapshot := env.app.Snapshot()
		cards := env.app.ReaderCards()
		return snapshot.Chosen == firstKey && len(cards) == 2 && cards[0].Open && cards[1].Open && strings.Contains(cards[0].Body, "Original planning message") && strings.Contains(cards[1].Body, "The planning reply") && snapshot.Box.Items[0].Cached && snapshot.Box.Items[2].Seen
	})
	env.app.ReaderCards()[1].Toggle()
	uitest.Wait(t, tt, "newer card folds", func() bool { return !env.app.ReaderCards()[1].Open })
	if listShows(original) || env.app.Snapshot().Box.Items[0].Seen {
		t.Fatal("prefetching or toggling another card must not mark it read", tt.Texts())
	}
	env.app.ReaderCards()[0].Toggle()
	tt.Frame()
	click("展开线程")
	oldChild := original + " 可离线阅读"
	latestChild := items[0].From + " Re: Planning 可离线阅读"
	if !listShows(oldChild) || !listShows(latestChild) || !listShows("收起线程") {
		t.Fatal("all messages should be listed under the thread", tt.Texts())
	}
	click(oldChild)
	uitest.Wait(t, tt, "select an individual message from the middle column", func() bool {
		return env.app.Snapshot().Chosen == firstKey && strings.Contains(env.app.ReaderCards()[0].Body, "Original planning message")
	})
	click("收起线程")
	if listShows(oldChild) || !strings.Contains(env.app.ReaderCards()[0].Body, "Original planning message") || env.app.Snapshot().Chosen != firstKey {
		t.Fatal("folding the middle list should preserve the right-hand reader", tt.Texts())
	}
	click("Separate planning")
	uitest.Wait(t, tt, "separate message opens normally", func() bool { return strings.Contains(env.app.Snapshot().MessageBody, "Unrelated planning message") })
	if len(env.app.ReaderCards()) != 1 || tt.HasText("全部展开") {
		t.Fatal("leaving the thread should remove its cards", tt.Texts())
	}
}

func TestThreadChildRevealsANewerBody(t *testing.T) {
	messages := make([]imapmock.Message, 4)
	for i := range messages {
		subject := fmt.Sprintf("Thread message %d", i+1)
		messages[i] = imapmock.NewMessage(subject, strings.Repeat(subject+" body\n", 28))
		messages[i].MessageID = fmt.Sprintf("<message-%d@example.org>", i+1)
		messages[i].References = "<discussion@example.org>"
	}
	env := newSyncEnv(t, []string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": messages}, mockPolicy())
	tt := env.tt

	uitest.Wait(t, tt, "thread indexed", func() bool { return tt.HasExactText("4") })
	if err := tt.Click("Thread message 4"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "thread loaded", func() bool {
		items := env.app.Snapshot().Box.Items
		return len(items) == 4 && items[3].Cached && items[0].Cached && tt.HasExactText("全部展开")
	})
	visible := func() bool {
		cards := env.app.ReaderCards()
		return len(cards) == 4 && cards[3].Selected && strings.Contains(cards[3].Body, "Thread message 4 body")
	}
	if cards := env.app.ReaderCards(); len(cards) != 4 || !cards[0].Selected || !cards[3].Open {
		t.Fatal("wrong initial thread state")
	}
	if err := tt.Click("展开线程"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	newest := env.app.Snapshot().Box.Items[0]
	if err := tt.Click(newest.From + " " + newest.Subject + " 可离线阅读"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "newest mail revealed in the reader", visible)
}

func TestCachedThreadGroupsOffline(t *testing.T) {
	dir := t.TempDir()
	cache, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{ID: "test", Email: "local@example.org"}
	const subject = "Re: Release planning"
	items := []mail.Summary{
		{UID: 3, Validity: 1, Subject: subject, From: "A <list@example.org>", MessageID: "latest@example.org", Parent: "missing-root@example.org", Seen: true},
		{UID: 2, Validity: 1, Subject: subject, From: "B <list@example.org>", MessageID: "unrelated@example.org", Parent: "different-root@example.org", Seen: true},
		{UID: 1, Validity: 1, Subject: subject, From: "C <list@example.org>", MessageID: "earlier@example.org", Parent: "missing-root@example.org", Seen: true},
	}
	if err := cache.StorePage(t.Context(), ac, "INBOX", storage.Page{Items: items, Validity: 1}, true); err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{"Latest reply", "Unrelated reply", "Earlier reply"} {
		if err := cache.PutBody(t.Context(), ac, "INBOX", items[i], imapmock.RawMessage(subject, body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	a, tt := openInbox(t, dir, ac, mc.Client{}, true)
	uitest.Wait(t, tt, "cache-only thread", func() bool {
		return len(a.Snapshot().Box.Items) == 3 && tt.HasExactText("2")
	})
	head := items[0].From + " " + subject + "，线程 2 封，0 封未读 可离线阅读"
	if err := tt.Click(head); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "read both bodies offline", func() bool {
		cards := a.ReaderCards()
		return tt.HasExactText("全部展开") && len(cards) == 2 && !cards[0].Open && strings.Contains(cards[1].Body, "Latest reply")
	})
	if err := tt.Click("全部展开"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "read earlier body offline", func() bool {
		cards := a.ReaderCards()
		return len(cards) == 2 && strings.Contains(cards[0].Body, "Earlier reply") && strings.Contains(cards[1].Body, "Latest reply")
	})
}

func TestThreadVisibilityReports(t *testing.T) {
	messages := make([]imapmock.Message, 4)
	for i := range messages {
		subject := fmt.Sprintf("Scroll mail %d", i+1)
		messages[i] = imapmock.NewMessage(subject, strings.Repeat(subject+" content\n", 48))
		messages[i].MessageID = fmt.Sprintf("<scroll-%d@example.org>", i)
		messages[i].References = "<scroll-thread@example.org>"
	}
	env := newSyncEnv(t, []string{"IMAP4rev1"}, false, false, map[string][]imapmock.Message{"INBOX": messages}, mockPolicy())
	tt := env.tt
	uitest.Wait(t, tt, "thread indexed", func() bool { return tt.HasExactText("4") })
	if err := tt.Click("Scroll mail 4"); err != nil {
		t.Fatal(err)
	}
	uitest.Wait(t, tt, "expanded and cached", func() bool {
		items := env.app.Snapshot().Box.Items
		cards := env.app.ReaderCards()
		if len(cards) != 4 {
			return false
		}
		for _, card := range cards {
			if !card.Open || card.Body == "" {
				return false
			}
		}
		return len(items) == 4 && items[3].Seen
	})
	initial := env.app.Snapshot()
	for _, s := range initial.Box.Items[:3] {
		if s.Seen {
			t.Fatal("body preload marked mail read")
		}
	}
	for _, card := range env.app.ReaderCards()[1:] {
		card.Viewed()
	}
	uitest.Wait(t, tt, "scroll marks crossed and final mail read", func() bool {
		for _, s := range env.app.Snapshot().Box.Items {
			if !s.Seen {
				return false
			}
		}
		for _, m := range env.srv.Messages("INBOX") {
			if !strings.Contains(strings.Join(m.Flags, " "), "\\Seen") {
				return false
			}
		}
		return true
	})
	if env.app.Snapshot().Chosen != initial.Chosen {
		t.Fatal("scroll changed toolbar selection")
	}
}
