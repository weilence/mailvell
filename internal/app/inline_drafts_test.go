package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	view "github.com/weilence/mailvell/internal/ui"
)

func TestInlineDraftPerMessageRestart(t *testing.T) {
	dir := t.TempDir()
	cfg, ac, _ := draftTestConfig()
	first := mail.Summary{UID: 1, Validity: 4, MessageID: "first@example.org", From: "林林 <lin@example.org>", To: ac.Email, Subject: "项目进展", Date: time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local), Seen: true}
	second := first
	second.UID = 2
	second.Parent = first.MessageID
	second.MessageID = "second@example.org"
	second.Date = first.Date.Add(time.Hour)
	b := &mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{second, first}}
	choose := func(a *app, s mail.Summary, body string) {
		a.resumeKey = b.Key(s)
		a.Chosen.Set(b.Key(s))
		a.Message.Set(&mail.Message{Summary: s, Body: body})
	}
	click := func(tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}

	a, disk := openDraftTestApp(t, dir, cfg)
	h := installTestWindows(t, a)
	a.Box.Set(b)
	choose(a, first, "第一封原文")
	tt := ui.NewTester(a.view, 1280, 820)
	click(tt, "内联回复")
	d := a.InlineDraft.Peek()
	d.Form.Body.Set("第一封回复")
	d.Form.Attachments.Set(&[]mail.Attachment{{Name: "A.txt", Data: []byte("A")}})
	tt.Frame()
	choose(a, second, "第二封原文")
	tt.Frame()
	if a.InlineDraft.Peek() != d || tt.HasText("第 1 封") || tt.HasText("回复此封") || tt.HasText("继续此封草稿") {
		t.Fatal("reading changed the reply target", tt.Texts())
	}
	click(tt, "回复")
	d2 := a.InlineDraft.Peek()
	if h.count() != 0 || d2.Target != b.Key(second) || d2.Form.Body.Peek() != "" || len(a.LocalDrafts.Peek()) != 1 || tt.HasText("本地草稿") || !tt.HasText("草稿箱") {
		t.Fatal(tt.Texts())
	}
	d2.Form.Body.Set("第二封回复")
	tt.Frame()
	choose(a, first, "第一封原文")
	tt.Frame()
	click(tt, "回复")
	if a.InlineDraft.Peek().Form != d.Form || len(a.composers) != 2 || h.count() != 0 {
		t.Fatal(tt.Texts())
	}
	a.Chosen.Set(key{})
	a.Message.Set(nil)
	tt.Frame()
	if a.InlineDraft.Peek() != nil || len(a.LocalDrafts.Peek()) != 2 {
		t.Fatal(tt.Texts())
	}
	checkClean(t, tt)
	tt.Close()
	a.stopDrafts()
	stored, err := disk.Drafts(t.Context(), "")
	if err != nil || len(stored) != 2 || stored[0].ID == stored[1].ID {
		t.Fatal(err, stored)
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, cache := openDraftTestApp(t, dir, cfg)
	defer cache.Close()
	defer reopened.stopDrafts()
	h2 := installTestWindows(t, reopened)
	reopened.Box.Set(b)
	choose(reopened, second, "第二封原文")
	right := ui.NewTester(reopened.view, 1280, 820)
	defer right.Close()
	reopened.restoreDrafts(reopened.Win)
	waitUI(t, right, "both drafts recovered", func() bool { return len(reopened.LocalDrafts.Peek()) == 2 })
	if h2.count() != 0 || !right.HasText("继续回复") {
		t.Fatal(right.Texts())
	}
	right.SetSystemMenus(true)
	click(right, "草稿箱")
	entries := strings.Join(right.Menu(), " ")
	right.CloseMenu()
	if !strings.Contains(entries, "09:00") || !strings.Contains(entries, "10:00") {
		t.Fatal("missing original message times", entries)
	}
	click(right, "内联回复")
	got := reopened.InlineDraft.Peek()
	if got.Form.Body.Peek() != "第二封回复" || !strings.Contains(got.Form.Quote.Peek(), "第二封原文") || got.Form.To.Peek() != second.From || len(*got.Form.Attachments.Peek()) != 0 {
		t.Fatal("second draft mixed with first")
	}
	choose(reopened, first, "第一封原文")
	right.Frame()
	click(right, "回复")
	got = reopened.InlineDraft.Peek()
	if got.Form.Body.Peek() != "第一封回复" || !strings.Contains(got.Form.Quote.Peek(), "第一封原文") || len(*got.Form.Attachments.Peek()) != 1 || got.Target != b.Key(first) {
		t.Fatal("wrong first draft")
	}
	for _, c := range reopened.composers {
		if c.Target == b.Key(first) && c.inReplyTo != first.MessageID || c.Target == b.Key(second) && c.inReplyTo != second.MessageID {
			t.Fatal(c.Target, c.inReplyTo)
		}
	}
	list := reopened.LocalDrafts.Peek()
	i := slices.IndexFunc(list, func(entry view.LocalDraft) bool { return entry.Parked && entry.Target == b.Key(second) })
	if i < 0 {
		t.Fatal("missing parked second draft")
	}
	left := list[i]
	other := second
	other.Validity++
	if left.Matches(b, other) || left.Matches(b, first) {
		t.Fatal("crossed UID or UIDVALIDITY")
	}
	other = second
	other.MessageID = "different@example.org"
	if left.Matches(b, other) {
		t.Fatal("crossed message identity")
	}
	click(right, "关闭草稿")
	click(right, "放弃并关闭")
	waitUI(t, right, "only first draft discarded", func() bool {
		list, err := cache.Drafts(t.Context(), "")
		return err == nil && len(list) == 1 && list[0].ID == left.ID
	})
	if !right.HasText("继续草稿") {
		t.Fatal("no draft entry on return to thread", right.Texts())
	}
	click(right, "继续草稿")
	options := right.Menu()
	if len(options) != 1 || !strings.Contains(options[0], "10:00") {
		t.Fatal(options)
	}
	if err := right.ChooseMenuItem(options[0]); err != nil {
		t.Fatal(err)
	}
	if selected := reopened.InlineDraft.Peek(); selected == nil || selected.Target != b.Key(second) || selected.Form.Body.Peek() != "第二封回复" || reopened.Chosen.Peek() != selected.Target {
		t.Fatal("wrong thread draft", right.Texts())
	}
	reopened.Chosen.Set(key{})
	reopened.Message.Set(nil)
	right.Frame()
	reopened.openLocalDraft(left.ID)
	if h2.count() != 1 || len(reopened.LocalDrafts.Peek()) != 1 || reopened.LocalDrafts.Peek()[0].Parked || !h2.lastTester().HasText("第二封回复") {
		t.Fatal("manual open of another draft failed")
	}
	checkClean(t, right, h2.lastTester())
}

func TestStandaloneDraftInAccountFolder(t *testing.T) {
	cfg, ac, _ := draftTestConfig()
	a, disk := openDraftTestApp(t, t.TempDir(), cfg)
	defer disk.Close()
	defer a.stopDrafts()
	h := installTestWindows(t, a)
	a.Box.Set(&mailbox{Account: ac, Folder: "draft", Folders: []mail.Folder{{Name: "draft", Role: mail.RoleDrafts, Selectable: true}}})
	main := ui.NewTester(a.view, 1280, 820)
	defer main.Close()
	if err := main.Click("写邮件"); err != nil {
		t.Fatal(err)
	}
	w := h.last()
	ct := h.lastTester()
	c := a.composers[0]
	c.Subject.Set("保存这封新邮件")
	ct.Frame()
	advanceDraftSave(ct)
	waitUI(t, main, "saved standalone draft in folder", func() bool { return main.HasText("保存这封新邮件") }, ct)
	capture(t, main, "draft-folder")
	count := w.focusCount
	if err := main.Click("继续编辑 保存这封新邮件"); err != nil || w.focusCount != count+1 || h.count() != 1 {
		t.Fatal(err, main.Texts())
	}
	c.Subject.Set("")
	ct.Frame()
	advanceDraftSave(ct)
	waitUI(t, main, "reverted draft removed", func() bool { return len(a.LocalDrafts.Peek()) == 0 && !main.HasText("保存这封新邮件") }, ct)
	checkClean(t, main, ct)
}
