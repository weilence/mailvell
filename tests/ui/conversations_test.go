package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func TestConversationThroughInbox(t *testing.T) {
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
	readerShows := func(label string) bool {
		reader, ok := tt.Find("会话邮件")
		if !ok {
			return false
		}
		for _, item := range tt.AccessAll() {
			if item.Name == label && item.Bounds.X >= reader.X && item.Bounds.W > 0 {
				return true
			}
		}
		return false
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	uitest.Wait(t, tt, "conversation indexed", func() bool {
		return len(env.app.Snapshot().Box.Items) == 3 && tt.HasExactText("2 封")
	})
	items := env.app.Snapshot().Box.Items
	header := items[0].From + " Re: Planning，会话 2 封，2 封未读"
	original := items[2].From + " Planning"
	if !listShows(header) || listShows(original) || !tt.HasExactText("Separate planning") {
		t.Fatal("only related messages should share a middle-list row", tt.Texts())
	}
	firstKey := env.app.Snapshot().Box.Key(items[2])
	click(header)
	uitest.Wait(t, tt, "read both bodies by opening the conversation once", func() bool {
		return readerShows("The planning reply") && readerShows("Original planning message")
	})
	if listShows(original) || env.app.Snapshot().Box.Items[2].Seen {
		t.Fatal("loading the conversation should leave the other mail unread", tt.Texts())
	}
	click("展开会话")
	oldChild := original + " 可离线阅读"
	latestChild := items[0].From + " Re: Planning 可离线阅读"
	if !listShows(oldChild) || !listShows(latestChild) || !listShows("收起会话") {
		t.Fatal("all messages should be listed under the conversation", tt.Texts())
	}
	click(oldChild)
	uitest.Wait(t, tt, "select an individual message from the middle column", func() bool {
		return env.app.Snapshot().Chosen == firstKey && readerShows("Original planning message")
	})
	click("收起会话")
	if listShows(oldChild) || !readerShows("Original planning message") || env.app.Snapshot().Chosen != firstKey {
		t.Fatal("folding the middle list should preserve the right-hand reader", tt.Texts())
	}
	click("Separate planning")
	uitest.Wait(t, tt, "separate message opens normally", func() bool { return tt.HasText("Unrelated planning message") })
	if listShows("展开邮件 Planning") || tt.HasText("会话 · 2 封邮件") {
		t.Fatal("leaving the conversation should remove its cards", tt.Texts())
	}
}

func TestConversationChildRevealsAnOlderBody(t *testing.T) {
	messages := make([]imapmock.Message, 4)
	for i := range messages {
		subject := fmt.Sprintf("Conversation message %d", i+1)
		messages[i] = imapmock.NewMessage(subject, strings.Repeat(subject+" body\n", 28))
		messages[i].MessageID = fmt.Sprintf("<message-%d@example.org>", i+1)
		messages[i].References = "<discussion@example.org>"
	}
	env := newSyncEnv(t, []string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": messages}, mockPolicy())
	tt := env.tt
	const oldest = "收起邮件 Conversation message 1"
	uitest.Wait(t, tt, "conversation indexed", func() bool { return tt.HasExactText("4 封") })
	if err := tt.Click("Conversation message 4"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "conversation loaded", func() bool {
		items := env.app.Snapshot().Box.Items
		return len(items) == 4 && items[3].Cached && tt.HasExactText("会话 · 4 封邮件")
	})
	visible := func() bool {
		header, ok := tt.AccessNamed(oldest)
		return ok && !header.Offscreen && header.Bounds.H > 0
	}
	if visible() {
		t.Fatal("the oldest mail is expected to start below the viewport")
	}
	if err := tt.Click("展开会话"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	old := env.app.Snapshot().Box.Items[3]
	if err := tt.Click(old.From + " " + old.Subject + " 可离线阅读"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "oldest mail revealed in the reader", visible)
}

func TestCachedGitHubDiscussionGroupsOffline(t *testing.T) {
	dir := t.TempDir()
	cache, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ac := mc.Account{ID: "test", Email: "local@example.org"}
	const subject = "Re: Release planning"
	items := []mc.Summary{
		{UID: 3, Validity: 1, Subject: subject, From: `"A (via GitHub)" <list@example.org>`, MessageID: "latest@example.org", Seen: true},
		{UID: 2, Validity: 1, Subject: subject, From: `"B (via GitHub)" <list@example.org>`, MessageID: "unrelated@example.org", Seen: true},
		{UID: 1, Validity: 1, Subject: subject, From: `"C (via GitHub)" <list@example.org>`, MessageID: "earlier@example.org", Seen: true},
	}
	if err := cache.StorePage(t.Context(), ac, "INBOX", mailcache.Page{Items: items, Validity: 1}, true); err != nil {
		t.Fatal(err)
	}
	for i, path := range []string{"27#discussioncomment-300", "270#discussioncomment-200", "27#discussioncomment-100"} {
		body := fmt.Sprintf("Update %d from the discussion.\n\nGitHub link: https://github.com/example/project/discussions/%s", i+1, path)
		if err := cache.PutBody(t.Context(), ac, "INBOX", items[i], imapmock.RawMessage(subject, body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	a, tt := openInbox(t, dir, ac, mc.Client{}, true)
	uitest.Wait(t, tt, "cache-only conversation", func() bool {
		return len(a.Snapshot().Box.Items) == 3 && tt.HasExactText("2 封")
	})
	head := items[0].From + " " + subject + "，会话 2 封，0 封未读 可离线阅读"
	if err := tt.Click(head); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "read original and newest bodies offline", func() bool {
		return tt.HasExactText("会话 · 2 封邮件") &&
			tt.HasText("discussioncomment-300") && tt.HasText("discussioncomment-100")
	})
	reader, ok := tt.Find("会话邮件")
	if !ok {
		t.Fatal(tt.Texts())
	}
	for _, item := range tt.AccessAll() {
		if item.Bounds.X >= reader.X && strings.Contains(item.Name, "discussioncomment-200") {
			t.Fatal("different discussion was merged into the reader", tt.Texts())
		}
	}
}
