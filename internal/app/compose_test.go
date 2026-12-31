package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestSenderChoices(t *testing.T) {
	a := acct.Account{ID: "primary", Email: "me@example.org", Outgoing: acct.Endpoint{Host: "default"}}
	cfg := mc.Config{Accounts: []acct.Account{a}, Identities: []acct.Identity{
		{ID: "other", AccountID: "other", Email: "unrelated@example.org"},
		{ID: "alias", AccountID: a.ID, Email: "alias@example.net"},
		{ID: "same", AccountID: a.ID, Email: a.Email},
	}}
	senders, j := senderChoices(cfg, a, nil)
	if len(senders) != 3 || j != 0 || senders[0].Outgoing.Host != "default" {
		t.Fatal(senders, j)
	}
	_, j = senderChoices(cfg, a, &mail.Summary{To: "alias@example.net", Cc: a.Email})
	if j != 1 {
		t.Fatal("reply should use matching alias")
	}
	_, j = senderChoices(cfg, a, &mail.Summary{To: a.Email})
	if j != 0 {
		t.Fatal("same address must prefer account SMTP")
	}
}

type sendCall struct {
	account  acct.Account
	identity acct.Identity
	draft    mail.Draft
}

func TestSenderLabels(t *testing.T) {
	senders := []acct.Identity{
		{Name: "工作", Email: "work@example.org", Outgoing: acct.Endpoint{Host: "smtp-a.example"}},
		{Name: "别名", Email: "work@example.org", Outgoing: acct.Endpoint{Host: "smtp-b.example"}},
		{Name: "另一个", Email: "other@example.org", Outgoing: acct.Endpoint{Host: "smtp-c.example"}},
	}
	want := []string{"工作 <work@example.org>  ·  smtp-a.example", "别名 <work@example.org>  ·  smtp-b.example", "另一个 <other@example.org>"}
	if labels := senderLabels(senders); !slices.Equal(labels, want) {
		t.Fatal(labels)
	}
	same := senderLabels([]acct.Identity{senders[0], senders[0]})
	if same[0] == same[1] || !strings.Contains(same[1], "（2）") {
		t.Fatal(same)
	}
}

func TestComposeWindow(t *testing.T) {
	ac := acct.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org", Outgoing: acct.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	alias := acct.Identity{ID: "alias", AccountID: "work", Name: "别名", Email: "alias@example.org", Outgoing: acct.Endpoint{Host: "smtp-alias.example", Port: "587", Security: "STARTTLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []acct.Account{ac}, Identities: []acct.Identity{alias}})
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	ttMain := ui.NewTester(a.view, 1200, 750)
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := ttMain.Click("写邮件"); err != nil {
		t.Fatal(err, ttMain.Texts())
	}
	if opened == nil || opened.account.ID != ac.ID {
		t.Fatal("new-mail window did not open with the current account", opened)
	}
	if opened.Labels.Peek()[0] != "工作邮箱 <work@example.org>" || opened.Labels.Peek()[1] != "别名 <alias@example.org>" {
		t.Fatal(opened.Labels.Peek())
	}

	var mu sync.Mutex
	var calls []sendCall
	release := make(chan struct{})
	a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		mu.Lock()
		calls = append(calls, sendCall{acc, i, d})
		mu.Unlock()
		<-release
		return "", nil, nil, nil
	}
	tt := ui.NewTester(opened.windowView, 880, 720)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	if !tt.HasExactText("发件人") || !tt.HasExactText("收件人") || !tt.HasExactText("主题") || !tt.HasExactText("正文") {
		t.Fatal(tt.Texts())
	}
	if tt.HasExactText("抄送") || tt.HasExactText("密送") {
		t.Fatal("cc and bcc should be collapsed by default", tt.Texts())
	}
	click("抄送/密送")
	if !tt.HasExactText("抄送") || !tt.HasExactText("密送") {
		t.Fatal("cc and bcc should expand", tt.Texts())
	}
	click("收起抄送/密送")
	if tt.HasExactText("抄送") || tt.HasExactText("密送") {
		t.Fatal("cc and bcc should collapse again", tt.Texts())
	}
	click("发件人")
	if err := tt.Click("别名 <alias@example.org>"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	click("收件人")
	tt.Type("friend@example.org")
	click("主题")
	tt.Type("周末计划")
	// The submit shortcut only sends from the body editor, not from other fields.
	tt.Key(ui.Cmd, ui.KeyEnter)
	if opened.Sending.Peek() {
		t.Fatal("submit shortcut outside the body must not send")
	}
	click("正文")
	tt.Type("你好，周末见。")
	capture(t, tt, "compose")
	// Repeated submission in the editor and on the button is ignored while
	// the first one runs.
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Key(ui.Cmd, ui.KeyEnter)
	if !opened.Sending.Peek() {
		t.Fatal("sending must be set synchronously")
	}
	_ = tt.Click("发送")
	close(release)
	waitUI(t, tt, "composer should close after acceptance", func() bool { return opened.Editor.Closed() })
	mu.Lock()
	if len(calls) != 1 {
		t.Fatal("duplicate submission", len(calls))
	}
	got := calls[0]
	mu.Unlock()
	if got.account.ID != ac.ID || got.identity.ID != alias.ID || got.draft.To != "friend@example.org" || got.draft.Subject != "周末计划" || !strings.Contains(got.draft.Body, "周末见") {
		t.Fatal("wrong delivery", got)
	}
	if a.Status.Peek() != "SMTP 已接受邮件" {
		t.Fatal(a.Status.Peek())
	}

	fresh := func(files []mail.Attachment) (*composer, *ui.Tester) {
		c := a.buildComposer(ac, []acct.Identity{ac.DefaultSender(), alias}, 0, "写邮件", mail.Draft{}, files, false, key{})
		return c, ui.NewTester(c.windowView, 880, 720)
	}
	// A clean draft closes without prompting.
	clean, tc := fresh(nil)
	cleanEvent := &mygo.CloseEvent{}
	clean.closeRequested(cleanEvent)
	if cleanEvent.DefaultPrevented() {
		t.Fatal("a clean draft must not block the window close event")
	}
	clean.requestClose()
	tc.Frame()
	if !clean.Editor.Closed() || tc.HasText("放弃未发送的邮件？") {
		t.Fatal("clean compose should close directly")
	}
	// A dirty draft asks, then keeps editing or discards as chosen.
	dirty, td := fresh(nil)
	if err := td.Click("正文"); err != nil {
		t.Fatal(err)
	}
	td.Type("还没写完")
	dirtyEvent := &mygo.CloseEvent{}
	dirty.closeRequested(dirtyEvent)
	if !dirtyEvent.DefaultPrevented() || !dirty.Confirming.Peek() {
		t.Fatal("the window close event must be blocked for unsent changes")
	}
	dirty.Confirming.Set(false)
	dirty.requestClose()
	td.Frame()
	if dirty.Editor.Closed() || !td.HasText("放弃未发送的邮件？") {
		t.Fatal("dirty compose must ask before closing", td.Texts())
	}
	capture(t, td, "discard")
	if err := td.Click("继续编辑"); err != nil {
		t.Fatal(err, td.Texts())
	}
	if dirty.Editor.Closed() || td.HasText("放弃未发送的邮件？") || !strings.Contains(dirty.Body.Peek(), "还没写完") {
		t.Fatal("keeping the draft lost its content", td.Texts())
	}
	dirty.requestClose()
	td.Frame()
	if err := td.Click("放弃并关闭"); err != nil {
		t.Fatal(err, td.Texts())
	}
	if !dirty.Editor.Closed() {
		t.Fatal("discarding must close the window")
	}
	// A failed submission keeps the fields, attachments and a real cause.
	a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		return "", nil, nil, errors.New("smtp refused")
	}
	failed, tf := fresh([]mail.Attachment{{Name: "report.pdf", Data: []byte("data")}})
	clickF := func(label string) {
		t.Helper()
		if err := tf.Click(label); err != nil {
			t.Fatal(err, tf.Texts())
		}
	}
	clickF("收件人")
	tf.Type("friend@example.org")
	clickF("主题")
	tf.Type("报告")
	clickF("正文")
	tf.Type("请查收附件")
	clickF("发送")
	waitUI(t, tf, "send failure should be shown", func() bool { return tf.HasText("发送失败 · smtp refused") })
	if failed.Editor.Closed() || failed.Sending.Peek() || failed.To.Peek() != "friend@example.org" || failed.Subject.Peek() != "报告" || !strings.Contains(failed.Body.Peek(), "请查收附件") || len(*failed.Attachments.Peek()) != 1 {
		t.Fatal("failure must retain the draft and attachments")
	}
	if !tf.HasText("report.pdf") {
		t.Fatal(tf.Texts())
	}
	// SMTP acceptance with a failed archive closes the window and leaves
	// a retryable copy and notice in the main window.
	a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		return "", []byte("raw-message"), errors.New("已发送文件夹不可用"), nil
	}
	archive, ta := fresh(nil)
	if err := ta.Click("收件人"); err != nil {
		t.Fatal(err)
	}
	ta.Type("friend@example.org")
	if err := ta.Click("发送"); err != nil {
		t.Fatal(err, ta.Texts())
	}
	waitUI(t, ta, "accepted mail should close the compose window", func() bool { return archive.Editor.Closed() })
	job := a.delivery.Pending()
	if !a.Pending.Peek() || job == nil || job.Raw == nil || !strings.Contains(a.Status.Peek(), "已发送文件夹不可用") {
		t.Fatal("archive failure must leave a retryable copy", job, a.Status.Peek())
	}
	ttMain.Frame()
	if !ttMain.HasText("已发送，归档待确认") || !ttMain.HasText("仅重试归档") {
		t.Fatal(ttMain.Texts())
	}
	checkClean(t, ttMain, tt, tc, td, tf, ta)
}

func TestForwardOpensWindow(t *testing.T) {
	a, tt, _, _, _, _ := inlineReplyFixture(t)
	b := *a.Box.Peek()
	a.Message.Set(&mail.Message{Summary: b.Items[0], Body: "原始正文内容", Attachments: []mail.Attachment{{Name: "plan.pdf", Data: []byte("pdf")}}})
	tt.Frame()
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := tt.Click("转发"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if opened == nil || opened.Inline || opened.Mode != "转发" || opened.Subject.Peek() != "Fwd: 季度计划" {
		t.Fatal("forward should open its own window", opened)
	}
	if len(opened.initialFiles) != 1 || opened.initialFiles[0].Name != "plan.pdf" || len(*opened.Attachments.Peek()) != 1 {
		t.Fatal("forward lost its attachments", opened.initialFiles)
	}
	if tt.HasText("放弃未发送的邮件？") {
		t.Fatal("forward must not replace the reading view")
	}
	checkClean(t, tt)
}

func TestComposeKeepsAccountAcrossInboxSwitch(t *testing.T) {
	acA := acct.Account{ID: "a", Name: "甲邮箱", Email: "a@example.org", Outgoing: acct.Endpoint{Host: "smtp-a.example", Port: "465", Security: "TLS"}}
	acB := acct.Account{ID: "b", Name: "乙邮箱", Email: "b@example.org", Outgoing: acct.Endpoint{Host: "smtp-b.example", Port: "465", Security: "TLS"}}
	a := newApp(mc.Store{}, mc.Config{Accounts: []acct.Account{acA, acB}, Identities: []acct.Identity{
		{ID: "alias-a", AccountID: "a", Name: "甲别名", Email: "alias-a@example.org", Outgoing: acct.Endpoint{Host: "smtp-alias-a.example", Port: "465", Security: "TLS"}},
		{ID: "alias-b", AccountID: "b", Name: "乙别名", Email: "alias-b@example.org", Outgoing: acct.Endpoint{Host: "smtp-alias-b.example", Port: "465", Security: "TLS"}},
	}})
	a.Box.Set(&mailbox{Account: acA, Folder: "INBOX"})
	tt := ui.NewTester(a.view, 1200, 750)
	var opened *composer
	a.openComposer = func(c *composer) { opened = c }
	if err := tt.Click("写邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if opened == nil || opened.account.ID != acA.ID {
		t.Fatal("new mail must start from the inbox's account", opened)
	}
	// Browsing another mailbox in the main window must not touch the draft.
	for _, label := range []string{"甲邮箱", "乙邮箱", "收件箱"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	waitUI(t, tt, "main inbox should switch to the other account", func() bool { return a.Box.Peek().Account.ID == acB.ID })
	waitUI(t, tt, "failed sync should settle", func() bool { return !a.Locked.Peek() })
	if opened.account.ID != acA.ID {
		t.Fatal("draft account changed with the inbox", opened.account)
	}
	if len(opened.Labels.Peek()) != 2 || !strings.Contains(opened.Labels.Peek()[0], "甲邮箱") || !strings.Contains(opened.Labels.Peek()[1], "甲别名") {
		t.Fatal("draft senders changed with the inbox", opened.Labels.Peek())
	}
	var mu sync.Mutex
	var got sendCall
	a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		mu.Lock()
		got = sendCall{acc, i, d}
		mu.Unlock()
		return "", nil, nil, nil
	}
	ct := ui.NewTester(opened.windowView, 880, 720)
	if err := ct.Click("发件人"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	if err := ct.Click("甲别名 <alias-a@example.org>"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	if err := ct.Click("收件人"); err != nil {
		t.Fatal(err)
	}
	ct.Type("friend@example.org")
	if err := ct.Click("发送"); err != nil {
		t.Fatal(err, ct.Texts())
	}
	waitUI(t, ct, "draft should send with its captured identity", func() bool { return opened.Editor.Closed() })
	mu.Lock()
	defer mu.Unlock()
	if got.account.ID != acA.ID || got.identity.ID != "alias-a" || got.identity.AccountID != acA.ID {
		t.Fatal("draft used the inbox's new account", got)
	}
	checkClean(t, tt, ct)
}

func inlineReplyFixture(t *testing.T) (*app, *ui.Tester, *testWindowHost, acct.Account, key, key) {
	t.Helper()
	ac := acct.Account{ID: "work", Name: "工作邮箱", Email: "work@example.org", Outgoing: acct.Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS"}}
	cfg := mc.Config{Accounts: []acct.Account{ac}, Identities: []acct.Identity{
		{ID: "alias", AccountID: "work", Name: "别名", Email: "alias@example.org", Outgoing: acct.Endpoint{Host: "smtp-alias.example", Port: "587", Security: "STARTTLS"}},
	}}
	a := newApp(mc.Store{}, cfg)
	h := installTestWindows(t, a)
	first := mail.Summary{UID: 1, Validity: 1, MessageID: "m1", Subject: "季度计划", From: "June <june@example.org>", To: "work@example.org", Cc: "team@example.org", Date: time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)}
	second := mail.Summary{UID: 2, Validity: 1, MessageID: "m2", Subject: "另一封邮件", From: "July <july@example.org>", To: "work@example.org", Date: time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)}
	b := &mailbox{Account: ac, Folder: "INBOX", Folders: []mail.Folder{{Name: "INBOX", Selectable: true}}, Items: []mail.Summary{first, second}}
	a.Box.Set(b)
	a.Chosen.Set(b.Key(first))
	a.Message.Set(&mail.Message{Summary: first, Body: "原始正文内容"})
	tt := ui.NewTester(a.view, 1200, 750)
	return a, tt, h, ac, b.Key(first), b.Key(second)
}

func openReplyForTest(t *testing.T, a *app, tt *ui.Tester, h *testWindowHost, label string) (*composer, *testNativeWindow, *ui.Tester) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if len(a.composers) == 0 {
		t.Fatalf("%s did not create a compose window", label)
	}
	w := h.last()
	c := a.composers[len(a.composers)-1]
	if c.win != w || w.spec.title != label || w.spec.modal || w.spec.parent != nil || w.spec.frameless != customTitleBar || w.spec.stateKey != "compose" {
		t.Fatalf("unexpected reply window: win=%v title=%q modal=%v parent=%v frameless=%v", c.win == w, w.spec.title, w.spec.modal, w.spec.parent, w.spec.frameless)
	}
	return c, w, w.testerNow()
}

func TestReplyWindow(t *testing.T) {
	t.Run("opens standalone windows with context and reply-all fields", func(t *testing.T) {
		a, tt, h, _, first, _ := inlineReplyFixture(t)
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		if c.Mode != "回复" || c.Inline || c.Target.UID != 0 {
			t.Fatal("reply must be a standalone composer", c.Mode, c.Inline, c.Target)
		}
		if !strings.Contains(c.To.Peek(), "june@example.org") || c.Subject.Peek() != "Re: 季度计划" || !strings.Contains(c.Body.Peek(), "原始正文内容") {
			t.Fatal(c.values())
		}
		if !ct.HasText("原始正文内容") || !ct.HasText("季度计划") || ct.HasText("放弃未发送的邮件？") {
			t.Fatal(ct.Texts())
		}
		if a.Chosen.Peek() != first || a.Message.Peek() == nil || a.Message.Peek().Body != "原始正文内容" {
			t.Fatal("reply must leave the reading view in place")
		}
		capture(t, ct, "reply-window")
		// The first window stays open while another reply-all window is
		// created; neither replaces the main view.
		click(tt, "全部回复")
		c2 := a.composers[len(a.composers)-1]
		w2 := h.last()
		ct2 := w2.testerNow()
		if c2 == c || w2 == w || c2.Mode != "全部回复" || !strings.Contains(c2.Cc.Peek(), "team@example.org") || !c2.CcOpen.Peek() {
			t.Fatal("reply-all did not open its own window", c2.Cc.Peek(), c2.CcOpen.Peek())
		}
		if !ct2.HasExactText("抄送") || !ct2.HasText("team@example.org") || !ct2.HasText("原始正文内容") {
			t.Fatal(ct2.Texts())
		}
		capture(t, ct2, "reply-all-window")
		if !w.IsDestroyed() && h.count() != 2 {
			t.Fatal("unexpected window count", h.count())
		}
		w.closeFromTitleBar(t, "关闭")
		if !w.IsDestroyed() || w2.IsDestroyed() {
			t.Fatal("clean reply window should close without prompting or closing the other window")
		}
		w2.closeFromTitleBar(t, "关闭")
		if !w2.IsDestroyed() {
			t.Fatal("second clean reply window should close")
		}
		if len(a.composers) != 0 || a.Chosen.Peek() != first || a.Message.Peek() == nil || a.Message.Peek().Body != "原始正文内容" {
			t.Fatal("closing reply windows disturbed the main view")
		}
		checkClean(t, tt, ct, ct2)
	})

	t.Run("dirty reply blocks only its own close", func(t *testing.T) {
		a, tt, h, _, _, second := inlineReplyFixture(t)
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		click(ct, "正文")
		ct.Type("我的补充")
		// Browsing another mail in the main window is not blocked and does
		// not touch the draft.
		click(tt, "另一封邮件")
		if a.Chosen.Peek() != second || w.IsDestroyed() || ct.HasText("放弃未发送的邮件？") ||
			!strings.Contains(c.Body.Peek(), "我的补充") {
			t.Fatalf("browsing must stay independent of the reply window: chosen=%v body=%q", a.Chosen.Peek() == second, c.Body.Peek())
		}
		// A native title-bar close of the dirty compose window is prevented.
		w.Close()
		if w.IsDestroyed() || !c.Confirming.Peek() {
			t.Fatal("dirty reply close was not intercepted")
		}
		ct.Frame()
		if !ct.HasText("放弃未发送的邮件？") {
			t.Fatal(ct.Texts())
		}
		click(ct, "继续编辑")
		if c.Confirming.Peek() || !strings.Contains(c.Body.Peek(), "我的补充") {
			t.Fatal("keeping the reply lost its content")
		}
		w.closeFromTitleBar(t, "关闭")
		ct.Frame()
		click(ct, "放弃并关闭")
		waitUI(t, tt, "discarding reply closes only its window", func() bool {
			return w.IsDestroyed() && len(a.composers) == 0 && c.Editor.Closed()
		})
		if a.Chosen.Peek() != second || tt.HasText("放弃未发送的邮件？") {
			t.Fatal("discarding the reply changed the main selection or prompted there")
		}
		checkClean(t, tt, ct)
	})

	t.Run("sends once and refuses close while sending", func(t *testing.T) {
		a, tt, h, ac, first, _ := inlineReplyFixture(t)
		var mu sync.Mutex
		var got []sendCall
		release := make(chan struct{})
		a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
			mu.Lock()
			got = append(got, sendCall{acc, i, d})
			mu.Unlock()
			<-release
			return "", nil, nil, nil
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		click := func(target *ui.Tester, label string) {
			t.Helper()
			if err := target.Click(label); err != nil {
				t.Fatal(err, target.Texts())
			}
		}
		click(ct, "正文")
		ct.Type("我的回复内容")
		ct.Key(ui.Cmd, ui.KeyEnter)
		ct.Key(ui.Cmd, ui.KeyEnter)
		_ = ct.Click("发送")
		if !c.Sending.Peek() {
			t.Fatal("sending must be set synchronously")
		}
		waitUI(t, ct, "delivery should start", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(got) == 1
		})
		w.Close()
		if w.IsDestroyed() || c.Failure.Peek() != "正在发送邮件，请稍候" {
			t.Fatal("sending must block closing", w.IsDestroyed(), c.Failure.Peek())
		}
		ct.Frame()
		if !ct.HasText("正在发送邮件，请稍候") || !ct.HasText("我的回复内容") {
			t.Fatal(ct.Texts())
		}
		close(release)
		waitUI(t, ct, "reply closes after acceptance", func() bool {
			return w.IsDestroyed() && c.Editor.Closed() && len(a.composers) == 0
		})
		tt.Frame()
		mu.Lock()
		if len(got) != 1 {
			t.Fatal("duplicate submission", len(got))
		}
		call := got[0]
		mu.Unlock()
		d := call.draft
		if call.account.ID != ac.ID || call.identity.ID != ac.ID || d.To != "June <june@example.org>" || d.Subject != "Re: 季度计划" || d.InReplyTo != "m1" || !strings.Contains(d.Body, "我的回复内容") {
			t.Fatal("wrong reply", call)
		}
		if a.Status.Peek() != "SMTP 已接受邮件" || a.Chosen.Peek() != first || a.Message.Peek() == nil || a.Message.Peek().Body != "原始正文内容" || tt.HasText("我的回复内容") {
			t.Fatal(tt.Texts(), a.Status.Peek())
		}
		checkClean(t, tt, ct)
	})

	t.Run("failure keeps content in the window and retries", func(t *testing.T) {
		a, tt, h, _, first, _ := inlineReplyFixture(t)
		a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
			return "", nil, nil, errors.New("smtp refused")
		}
		c, w, ct := openReplyForTest(t, a, tt, h, "回复")
		if err := ct.Click("正文"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		ct.Type("保留我的回复")
		if err := ct.Click("发送"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, ct, "failure banner", func() bool { return ct.HasText("发送失败 · smtp refused") })
		if w.IsDestroyed() || c.Sending.Peek() || !strings.Contains(c.Body.Peek(), "保留我的回复") || !ct.HasText("保留我的回复") {
			t.Fatal("draft lost after failure", ct.Texts())
		}
		if a.Chosen.Peek() != first || a.Message.Peek() == nil || a.Message.Peek().Body != "原始正文内容" {
			t.Fatal("failure changed the main reading view")
		}
		a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
			return "", nil, nil, nil
		}
		if err := ct.Click("发送"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, tt, "reply closes after retry", func() bool {
			return w.IsDestroyed() && len(a.composers) == 0 && c.Editor.Closed()
		})
		checkClean(t, tt, ct)
	})
}

func TestReplyToMailingListUsesStandardHeaders(t *testing.T) {
	original := mail.Summary{From: "author@example.org", ReplyTo: "other@example.org", To: "me@example.org",
		MessageID: "current@example.org", Parent: "parent@example.org", Subject: "Topic",
		Thread:  mail.ThreadHeaders{References: "root@example.org parent@example.org"},
		Headers: mail.MessageHeaders{ListPost: "<mailto:dev@example.org?bcc=hidden@example.org>"}}
	d := reply(original, "Body", "回复至邮件列表", mc.Config{})
	if d.To != "dev@example.org" || d.Cc != "" || d.Bcc != "" || d.InReplyTo != "current@example.org" ||
		d.References != "root@example.org parent@example.org" || d.Subject != "Re: Topic" {
		t.Fatal(d)
	}
	direct := reply(original, "Body", "回复", mc.Config{})
	if direct.To != "other@example.org" {
		t.Fatal(direct)
	}
	forward := reply(original, "Body", "转发", mc.Config{})
	if forward.InReplyTo != "" || forward.References != "" || !strings.Contains(forward.Body, "发件人: author@example.org") {
		t.Fatal(forward)
	}
}

func TestListReplyFromReaderOpensDraft(t *testing.T) {
	a, tt, h, _, first, _ := inlineReplyFixture(t)
	b := *a.Box.Peek()
	b.Items = append([]mail.Summary(nil), b.Items...)
	at := b.Find(first)
	b.Items[at].Headers = mail.MessageHeaders{Sender: "owner@example.org", ListID: "Dev <dev.example.org>", ListPost: "<mailto:dev@example.org>", ListUnsubscribe: "<mailto:dev-unsubscribe@example.org>"}
	b.Items[at].Thread = mail.ThreadHeaders{References: "root@example.org"}
	b.Items[at].ReplyTo = "author@example.org"
	a.publish(&b)
	a.Message.Set(&mail.Message{Summary: b.Items[at], Body: "A list message"})
	tt.Frame()
	c, w, ct := openReplyForTest(t, a, tt, h, "回复至邮件列表")
	if c.To.Peek() != "dev@example.org" || c.Cc.Peek() != "" || c.inReplyTo != "m1" || c.references != "root@example.org" || w.IsDestroyed() {
		t.Fatal(c)
	}
	rec := a.draftRecordFor(c)
	if rec.Mode != "回复至邮件列表" || rec.References != "root@example.org" {
		t.Fatal(rec)
	}
	checkClean(t, tt, ct)
}

func TestComposeWindowIsolation(t *testing.T) {
	ac := acct.Account{ID: "local", Email: "sender@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []acct.Account{ac}})
	open := func() (*composer, *ui.Tester) {
		c := a.buildComposer(ac, []acct.Identity{ac.DefaultSender()}, 0, "写邮件", mail.Draft{}, nil, false, key{})
		tt := ui.NewTester(c.windowView, 880, 720)
		t.Cleanup(tt.Close)
		return c, tt
	}
	first, left := open()
	second, right := open()
	if err := left.Click("主题"); err != nil {
		t.Fatal(err)
	}
	left.Type("第一封")
	if err := right.Click("正文"); err != nil {
		t.Fatal(err)
	}
	right.Type("第二封")
	first.requestClose()
	left.Frame()
	if err := left.Click("放弃并关闭"); err != nil {
		t.Fatal(err)
	}
	right.Type("继续编辑")
	right.Frame()
	if !first.closed || second.closed || second.Confirming.Peek() || second.Subject.Peek() != "" || second.Body.Peek() != "第二封继续编辑" {
		t.Fatal("closing one editor changed the other window or its input focus", right.Texts())
	}
	for _, tt := range []*ui.Tester{left, right} {
		if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
			t.Fatal(tt.Untracked(), tt.StaticEffects())
		}
	}
}

func TestInlineReplyTargetAndHandoff(t *testing.T) {
	ac := acct.Account{ID: "work", Name: "工作", Email: "team@example.org"}
	a := newApp(mc.Store{}, mc.Config{Accounts: []acct.Account{ac}})
	h := installTestWindows(t, a)
	first := mail.Summary{UID: 1, Validity: 3, MessageID: "first", From: "林林 <lin@example.org>", To: ac.Email, Subject: "项目进展", Seen: true}
	second := mail.Summary{UID: 2, Validity: 3, Parent: "first", From: "June <june@example.org>", To: ac.Email, Subject: "Re: 项目进展", Seen: true}
	b := &mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{second, first}}
	a.Box.Set(b)
	a.Chosen.Set(b.Key(first))
	a.Message.Set(&mail.Message{Summary: first, Body: "这是第一封邮件。", Attachments: []mail.Attachment{{Name: "原始附件.txt"}}})
	tt := ui.NewTester(a.view, 1280, 820)
	defer tt.Close()
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("内联回复")
	d := a.InlineDraft.Peek()
	if d == nil || d.Target != b.Key(first) || d.Form.To.Peek() != first.From || len(*d.Form.Attachments.Peek()) != 0 || !tt.HasText("引用原文") {
		t.Fatal(tt.Texts())
	}
	d.Form.Body.Set("请查收最新进展")
	tt.Frame()
	capture(t, tt, "inline")
	a.resumeKey = b.Key(second)
	a.Chosen.Set(b.Key(second))
	a.Message.Set(&mail.Message{Summary: second, Body: "第二封邮件"})
	tt.Frame()
	if d != a.InlineDraft.Peek() || d.Form.To.Peek() != first.From || !strings.Contains(d.Form.MessageText(), "第一封") {
		t.Fatal("viewing a sibling must not retarget a draft")
	}
	click("回复")
	next := a.InlineDraft.Peek()
	if next == nil || next.Target != b.Key(second) || next.Form.To.Peek() != second.From || next.Form.Body.Peek() != "" || h.count() != 1 {
		t.Fatal("wrong draft target", tt.Texts())
	}
	original := h.lastTester()
	if !original.HasText("请查收最新进展") || !strings.Contains(a.composers[0].draftRecord().Body, "第一封") {
		t.Fatal("lost previous draft", original.Texts())
	}
	click("引用原文")
	click("移除引用")
	if next.Form.MessageText() != "" {
		t.Fatal("quote still included")
	}
	next.Form.Attachments.Set(&[]mail.Attachment{{Name: "a.txt"}, {Name: "b.txt"}})
	tt.Frame()
	click("移除 a.txt")
	if files := *next.Form.Attachments.Peek(); len(files) != 1 || files[0].Name != "b.txt" {
		t.Fatal(files)
	}
	click("关闭草稿")
	click("放弃并关闭")
	if a.InlineDraft.Peek() != nil || h.last().IsDestroyed() {
		t.Fatal("discard closed an unrelated draft")
	}
	click("内联回复")
	last := a.InlineDraft.Peek()
	last.Form.Body.Set("保留这份草稿")
	click("固定到常用")
	a.updateConfig(mc.Config{})
	a.refreshDraftSenders()
	tt.Frame()
	if a.InlineDraft.Peek() != nil || len(a.Pinned.Peek()) != 0 || h.count() != 2 || last.Form.From.Peek() != chooseSenderLabel || last.Form.Body.Peek() != "保留这份草稿" {
		t.Fatal("removed account left a hidden draft or pinned folder")
	}
	checkClean(t, tt, original, h.lastTester())
}
