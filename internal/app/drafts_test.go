package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/drafts"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func draftTestConfig() (mc.Config, acct.Account, acct.Identity) {
	ac := acct.Account{
		ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming: acct.Endpoint{Host: "imap.example.org", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing: acct.Endpoint{Host: "smtp.example.org", Port: "465", Username: "work@example.org", Security: "TLS"},
	}
	alias := acct.Identity{
		ID: "alias", AccountID: "work", Name: "别名", Email: "alias@example.org",
		Outgoing: acct.Endpoint{Host: "smtp-alias.example.org", Port: "587", Username: "alias@example.org", Security: "STARTTLS"},
	}
	return mc.Config{Accounts: []acct.Account{ac}, Identities: []acct.Identity{alias}}, ac, alias
}

func openDraftTestApp(t *testing.T, dir string, cfg mc.Config) (*app, *storage.Cache) {
	t.Helper()
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.disk = disk
	return a, disk
}

func advanceDraftSave(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(drafts.DefaultDebounce + time.Second)
}

func sameDraftAttachments(got, want []mail.Attachment) bool {
	if len(got) != len(want) {
		return false
	}
	for j := range want {
		if got[j].Name != want[j].Name || string(got[j].Data) != string(want[j].Data) {
			return false
		}
	}
	return true
}

func TestDraftAutosaveRestartAndDiscard(t *testing.T) {
	dir := t.TempDir()
	cfg, ac, alias := draftTestConfig()
	a1, disk1 := openDraftTestApp(t, dir, cfg)
	var opened []*composer
	a1.openComposer = func(c *composer) { opened = append(opened, c) }
	main1 := ui.NewTester(a1.view, 1200, 750)
	if err := main1.Click("写邮件"); err != nil {
		t.Fatal(err, main1.Texts())
	}
	if len(opened) != 1 {
		t.Fatalf("new-mail composer did not open: %d", len(opened))
	}
	c1 := opened[0]
	ct1 := ui.NewTester(c1.windowView, 880, 720)
	click := func(tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	// An untouched new mail is not persisted even after the debounce passes.
	advanceDraftSave(ct1)
	if drafts, err := disk1.Drafts(context.Background(), ""); err != nil || len(drafts) != 0 {
		t.Fatalf("blank draft was saved: %+v %v", drafts, err)
	}
	click(ct1, "发件人")
	click(ct1, alias.Name+" <"+alias.Email+">")
	click(ct1, "收件人")
	ct1.Type("friend@example.org")
	click(ct1, "抄送/密送")
	click(ct1, "抄送")
	ct1.Type("team@example.org")
	click(ct1, "密送")
	ct1.Type("hidden@example.org")
	click(ct1, "主题")
	ct1.Type("重启后的草稿")
	click(ct1, "正文")
	ct1.Type("第一段\n\n第二段")
	attachments := []mail.Attachment{{Name: "预算表.txt", Data: []byte("synthetic attachment bytes")}}
	c1.Attachments.Set(&attachments)
	advanceDraftSave(ct1)
	var saved storage.Draft
	waitUI(t, ct1, "autosave should persist the draft", func() bool {
		drafts, err := disk1.Drafts(context.Background(), "")
		if err != nil || len(drafts) != 1 {
			return false
		}
		saved = drafts[0]
		return saved.Subject == "重启后的草稿" && len(saved.Attachments) == 1
	})
	if saved.Mode != "写邮件" || saved.Inline || saved.AccountID != ac.ID || saved.SenderID != alias.ID ||
		saved.To != "friend@example.org" || saved.Cc != "team@example.org" || saved.Bcc != "hidden@example.org" ||
		saved.Body != "第一段\n\n第二段" || !sameDraftAttachments(saved.Attachments, attachments) {
		t.Fatalf("wrong persisted draft: %+v", saved)
	}
	if saved.AccountSignature != drafts.AccountSignature(ac) || saved.SenderSignature != drafts.SenderSignature(alias) {
		t.Fatal("draft did not retain the selected identity signatures")
	}
	checkClean(t, main1, ct1)
	ct1.Close()
	main1.Close()
	a1.stopDrafts()
	if err := disk1.Close(); err != nil {
		t.Fatal(err)
	}

	// Rebuild the app against the same temporary cache, like a restart.
	a2, disk2 := openDraftTestApp(t, dir, cfg)
	a2.Locked.Set(true)
	var restored []*composer
	a2.openComposer = func(c *composer) { restored = append(restored, c) }
	main2 := ui.NewTester(a2.start, 1200, 750)
	waitUI(t, main2, "saved draft should be restored automatically", func() bool { return len(restored) == 1 })
	c2 := restored[0]
	if !c2.Recovered || c2.Inline || c2.Editor.ID() != saved.ID || c2.Mode != "写邮件" ||
		c2.account.ID != ac.ID || c2.From.Peek() != alias.Name+" <"+alias.Email+">" ||
		c2.To.Peek() != saved.To || c2.Cc.Peek() != saved.Cc || c2.Bcc.Peek() != saved.Bcc ||
		c2.Subject.Peek() != saved.Subject || c2.Body.Peek() != saved.Body ||
		!sameDraftAttachments(*c2.Attachments.Peek(), saved.Attachments) {
		t.Fatalf("restored draft differs: %+v", c2.values())
	}
	ct2 := ui.NewTester(c2.windowView, 880, 720)
	if c2.WindowTitle() != "恢复草稿 · 写邮件" || !ct2.HasText("已从本机恢复未发送的草稿，继续编辑后会自动保存。") ||
		!ct2.HasText("重启后的草稿") || !ct2.HasText("预算表.txt") {
		t.Fatal(ct2.Texts())
	}
	// A restored draft is unsent content: closing asks even before any edit.
	c2.requestClose()
	ct2.Frame()
	if c2.Editor.Closed() || !ct2.HasText("放弃未发送的邮件？") {
		t.Fatal("restored draft must ask before closing", ct2.Texts())
	}
	click(ct2, "继续编辑")
	if c2.Editor.Closed() || ct2.HasText("放弃未发送的邮件？") || c2.Body.Peek() != saved.Body {
		t.Fatal("keeping the restored draft lost its content", ct2.Texts())
	}
	c2.requestClose()
	ct2.Frame()
	click(ct2, "放弃并关闭")
	if !c2.Editor.Closed() {
		t.Fatal("discarding should close the restored composer")
	}
	waitUI(t, main2, "discard should delete the local draft", func() bool {
		_, err := disk2.Draft(context.Background(), saved.ID)
		return errors.Is(err, sql.ErrNoRows)
	})
	checkClean(t, main2, ct2)
	ct2.Close()
	main2.Close()
	a2.stopDrafts()
	if err := disk2.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDraftSendFailureKeepsAndSuccessDeletes(t *testing.T) {
	dir := t.TempDir()
	cfg, ac, _ := draftTestConfig()
	a1, disk1 := openDraftTestApp(t, dir, cfg)
	var opened []*composer
	a1.openComposer = func(c *composer) { opened = append(opened, c) }
	main1 := ui.NewTester(a1.view, 1200, 750)
	if err := main1.Click("写邮件"); err != nil {
		t.Fatal(err, main1.Texts())
	}
	c1 := opened[0]
	ct1 := ui.NewTester(c1.windowView, 880, 720)
	click := func(tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click(ct1, "收件人")
	ct1.Type("friend@example.org")
	click(ct1, "主题")
	ct1.Type("发送失败也要保留")
	click(ct1, "正文")
	ct1.Type("请保留这段正文")
	attachments := []mail.Attachment{{Name: "resume.bin", Data: []byte{0, 1, 2, 3}}}
	c1.Attachments.Set(&attachments)
	advanceDraftSave(ct1)
	var saved storage.Draft
	waitUI(t, ct1, "draft should be saved before send", func() bool {
		drafts, err := disk1.Drafts(context.Background(), "")
		if err != nil || len(drafts) != 1 {
			return false
		}
		saved = drafts[0]
		return saved.Subject == "发送失败也要保留"
	})
	calls := 0
	a1.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		calls++
		return "", nil, nil, errors.New("smtp refused")
	}
	click(ct1, "发送")
	waitUI(t, ct1, "send failure should be shown", func() bool { return ct1.HasText("发送失败 · smtp refused") })
	if c1.Editor.Closed() || c1.Sending.Peek() || calls != 1 || c1.Subject.Peek() != "发送失败也要保留" ||
		c1.Body.Peek() != "请保留这段正文" || len(*c1.Attachments.Peek()) != 1 {
		t.Fatalf("failure did not retain the draft: closed=%v calls=%d", c1.Editor.Closed(), calls)
	}
	kept, err := disk1.Draft(context.Background(), saved.ID)
	if err != nil || kept.Subject != saved.Subject || kept.Body != saved.Body ||
		!sameDraftAttachments(kept.Attachments, attachments) {
		t.Fatalf("send failure lost the local draft: %+v %v", kept, err)
	}
	checkClean(t, main1, ct1)
	ct1.Close()
	main1.Close()
	a1.stopDrafts()
	if err := disk1.Close(); err != nil {
		t.Fatal(err)
	}

	a2, disk2 := openDraftTestApp(t, dir, cfg)
	a2.Locked.Set(true)
	var restored []*composer
	a2.openComposer = func(c *composer) { restored = append(restored, c) }
	main2 := ui.NewTester(a2.start, 1200, 750)
	waitUI(t, main2, "draft kept after failure should restore", func() bool { return len(restored) == 1 })
	c2 := restored[0]
	if !c2.Recovered || c2.account.ID != ac.ID || c2.Subject.Peek() != "发送失败也要保留" ||
		c2.Body.Peek() != "请保留这段正文" || !sameDraftAttachments(*c2.Attachments.Peek(), attachments) {
		t.Fatalf("failed-send draft did not restore intact: %+v", c2.values())
	}
	ct2 := ui.NewTester(c2.windowView, 880, 720)
	calls = 0
	a2.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		calls++
		return "", nil, nil, nil
	}
	click(ct2, "发送")
	waitUI(t, ct2, "successful send should close the restored composer", func() bool { return c2.Editor.Closed() })
	waitUI(t, ct2, "successful send must delete the local draft", func() bool {
		_, err := disk2.Draft(context.Background(), saved.ID)
		return errors.Is(err, sql.ErrNoRows)
	})
	if calls != 1 {
		t.Fatalf("restored draft submitted %d times", calls)
	}
	checkClean(t, main2, ct2)
	ct2.Close()
	main2.Close()
	a2.stopDrafts()
	if err := disk2.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDraftStopFlushesOpenDraft(t *testing.T) {
	dir := t.TempDir()
	cfg, _, _ := draftTestConfig()
	a1, disk1 := openDraftTestApp(t, dir, cfg)
	var opened []*composer
	a1.openComposer = func(c *composer) { opened = append(opened, c) }
	main1 := ui.NewTester(a1.view, 1200, 750)
	if err := main1.Click("写邮件"); err != nil {
		t.Fatal(err, main1.Texts())
	}
	c1 := opened[0]
	ct1 := ui.NewTester(c1.windowView, 880, 720)
	if err := ct1.Click("收件人"); err != nil {
		t.Fatal(err, ct1.Texts())
	}
	ct1.Type("friend@example.org")
	if err := ct1.Click("主题"); err != nil {
		t.Fatal(err, ct1.Texts())
	}
	ct1.Type("退出前最后修改")
	if err := ct1.Click("正文"); err != nil {
		t.Fatal(err, ct1.Texts())
	}
	ct1.Type("尚未经过防抖窗口的正文")
	// No clock advance: closing the tester and stopping the app must flush the
	// still-open draft as a graceful exit would.
	ct1.Close()
	main1.Close()
	a1.stopDrafts()
	drafts, err := disk1.Drafts(context.Background(), "")
	if err != nil || len(drafts) != 1 || drafts[0].Subject != "退出前最后修改" ||
		!strings.Contains(drafts[0].Body, "尚未经过防抖窗口的正文") {
		t.Fatalf("stop did not flush the open draft: %+v %v", drafts, err)
	}
	saved := drafts[0]
	if err := disk1.Close(); err != nil {
		t.Fatal(err)
	}

	a2, disk2 := openDraftTestApp(t, dir, cfg)
	defer disk2.Close()
	a2.Locked.Set(true)
	var restored []*composer
	a2.openComposer = func(c *composer) { restored = append(restored, c) }
	main2 := ui.NewTester(a2.start, 1200, 750)
	waitUI(t, main2, "draft flushed at exit should restore", func() bool { return len(restored) == 1 })
	c2 := restored[0]
	if !c2.Recovered || c2.Editor.ID() != saved.ID || c2.Subject.Peek() != saved.Subject ||
		c2.Body.Peek() != saved.Body {
		t.Fatalf("exit-flushed draft did not restore: %+v", c2.values())
	}
	ct2 := ui.NewTester(c2.windowView, 880, 720)
	checkClean(t, main2, ct2)
	ct2.Close()
	main2.Close()
	a2.stopDrafts()
}

func TestDraftDebounceSettingAndRuntimeReschedule(t *testing.T) {
	dir := t.TempDir()
	cfg, _, _ := draftTestConfig()
	settings := mc.DefaultSyncSettings()
	settings.DraftDebounceMilliseconds = 200
	cfg.Sync = &settings
	a, disk := openDraftTestApp(t, dir, cfg)
	defer disk.Close()
	defer a.stopDrafts()
	var opened []*composer
	a.openComposer = func(c *composer) { opened = append(opened, c) }
	main := ui.NewTester(a.view, 1200, 750)
	if err := main.Click("写邮件"); err != nil {
		t.Fatal(err, main.Texts())
	}
	if len(opened) != 1 {
		t.Fatalf("composer did not open: %d", len(opened))
	}
	c := opened[0]
	ct := ui.NewTester(c.windowView, 880, 720)
	click := func(label string) {
		t.Helper()
		if err := ct.Click(label); err != nil {
			t.Fatal(err, ct.Texts())
		}
	}
	click("主题")
	ct.Type("第一次")
	ct.Advance(150 * time.Millisecond)
	if drafts, err := disk.Drafts(context.Background(), ""); err != nil || len(drafts) != 0 {
		t.Fatalf("200ms debounce fired too early: %+v %v", drafts, err)
	}
	ct.Advance(100 * time.Millisecond)
	waitUI(t, ct, "configured debounce saves", func() bool {
		drafts, err := disk.Drafts(context.Background(), "")
		return err == nil && len(drafts) == 1 && drafts[0].Subject == "第一次"
	})
	// Change the persisted setting while an edit timer is already pending.
	next := *a.Config.Peek()
	syncSettings := next.EffectiveSync()
	syncSettings.DraftDebounceMilliseconds = 700
	next.Sync = &syncSettings
	a.updateConfig(next)
	click("主题")
	ct.Key(ui.Cmd, ui.KeyA)
	ct.Type("第二次")
	ct.Advance(300 * time.Millisecond)
	if drafts, err := disk.Drafts(context.Background(), ""); err != nil || len(drafts) != 1 || drafts[0].Subject != "第一次" {
		t.Fatalf("pending timer was not rescheduled to the new delay: %+v %v", drafts, err)
	}
	ct.Advance(450 * time.Millisecond)
	waitUI(t, ct, "rescheduled debounce saves", func() bool {
		drafts, err := disk.Drafts(context.Background(), "")
		return err == nil && len(drafts) == 1 && drafts[0].Subject == "第二次"
	})
	// Forced exit still persists immediately, regardless of the long debounce.
	click("正文")
	ct.Type("强制退出前尚未经过防抖")
	ct.Close()
	main.Close()
	a.stopDrafts()
	drafts, err := disk.Drafts(context.Background(), "")
	if err != nil || len(drafts) != 1 || drafts[0].Subject != "第二次" ||
		!strings.Contains(drafts[0].Body, "强制退出前尚未经过防抖") {
		t.Fatalf("forced flush ignored or broken under configured debounce: %+v %v", drafts, err)
	}
}

func TestDraftSaveInFlightEditAndSendDeleteRace(t *testing.T) {
	dir := t.TempDir()
	cfg, _, _ := draftTestConfig()
	a, disk := openDraftTestApp(t, dir, cfg)
	defer disk.Close()
	var opened []*composer
	a.openComposer = func(c *composer) { opened = append(opened, c) }
	main := ui.NewTester(a.view, 1200, 750)
	if err := main.Click("写邮件"); err != nil {
		t.Fatal(err, main.Texts())
	}
	c := opened[0]
	ct := ui.NewTester(c.windowView, 880, 720)
	click := func(label string) {
		t.Helper()
		if err := ct.Click(label); err != nil {
			t.Fatal(err, ct.Texts())
		}
	}
	// Block the first save in the background worker, edit while it is in
	// flight, and confirm the latest text wins once it is released.
	originalSave := a.saveDraft
	var once sync.Once
	var blocked atomic.Bool
	release := make(chan struct{})
	a.saveDraft = func(ctx context.Context, d storage.Draft) (storage.Draft, error) {
		once.Do(func() {
			blocked.Store(true)
			<-release
		})
		return originalSave(ctx, d)
	}
	click("正文")
	ct.Type("第一版")
	advanceDraftSave(ct)
	waitUI(t, ct, "first save should be in flight", func() bool { return blocked.Load() })
	click("正文")
	ct.Type(" 第二版")
	advanceDraftSave(ct)
	close(release)
	waitUI(t, ct, "latest edit should be persisted after in-flight save", func() bool {
		drafts, err := disk.Drafts(context.Background(), "")
		return err == nil && len(drafts) == 1 && drafts[0].Body == "第一版 第二版"
	})
	if !strings.Contains(c.Body.Peek(), "第二版") || !ct.HasText("第一版 第二版") {
		t.Fatal("edit while saving lost the draft content", ct.Texts())
	}

	// Block a save again, submit successfully while it is in flight, and
	// verify the queued delete runs after every queued save.
	firstHook := a.saveDraft
	var once2 sync.Once
	var blocked2 atomic.Bool
	release2 := make(chan struct{})
	a.saveDraft = func(ctx context.Context, d storage.Draft) (storage.Draft, error) {
		once2.Do(func() {
			blocked2.Store(true)
			<-release2
		})
		return firstHook(ctx, d)
	}
	click("正文")
	ct.Type("！")
	advanceDraftSave(ct)
	waitUI(t, ct, "second blocked save should be in flight", func() bool { return blocked2.Load() })
	a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
		return "", nil, nil, nil
	}
	click("发送")
	waitUI(t, ct, "composer should close after success while save is blocked", func() bool { return c.Editor.Closed() })
	before, err := disk.Drafts(context.Background(), "")
	if err != nil || len(before) != 1 {
		t.Fatalf("draft should still exist before the blocked save completes: %+v %v", before, err)
	}
	close(release2)
	checkClean(t, main, ct)
	ct.Close()
	main.Close()
	a.stopDrafts()
	after, err := disk.Drafts(context.Background(), "")
	if err != nil || len(after) != 0 {
		t.Fatalf("send/save race resurrected the local draft: %+v %v", after, err)
	}
}

func TestReplyDraftRestoresStandalone(t *testing.T) {
	dir := t.TempDir()
	a1, tt1, h, _, _, _ := inlineReplyFixture(t)
	disk1, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a1.disk = disk1
	click := func(tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click(tt1, "回复")
	replyWin := h.last()
	ct1 := h.lastTester()
	click(ct1, "发件人")
	click(ct1, "别名 <alias@example.org>")
	click(ct1, "正文")
	ct1.Type("独立回复草稿正文")
	advanceDraftSave(ct1)
	var saved storage.Draft
	waitUI(t, ct1, "reply should autosave as a local draft", func() bool {
		drafts, err := disk1.Drafts(context.Background(), "")
		if err != nil || len(drafts) != 1 {
			return false
		}
		saved = drafts[0]
		return strings.Contains(saved.Body, "独立回复草稿正文")
	})
	if saved.Inline || saved.Mode != "回复" || saved.InReplyTo != "m1" ||
		saved.AccountID != "work" || saved.SenderID != "alias" ||
		!strings.Contains(saved.To, "june@example.org") || saved.Subject != "Re: 季度计划" {
		t.Fatalf("reply draft metadata wrong: %+v", saved)
	}
	// A forced teardown (the same path as exiting the app with the compose
	// window still open) flushes the unsent draft for the next start.
	replyWin.destroy()
	if !replyWin.IsDestroyed() {
		t.Fatal("reply window did not close cleanly")
	}
	checkClean(t, tt1, ct1)
	tt1.Close()
	a1.stopDrafts()
	if err := disk1.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := *a1.Config.Peek()
	a2 := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	disk2, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a2.disk = disk2
	a2.Locked.Set(true)
	var restored []*composer
	a2.openComposer = func(c *composer) { restored = append(restored, c) }
	main2 := ui.NewTester(a2.start, 1200, 750)
	waitUI(t, main2, "reply should restore as a standalone composer", func() bool { return len(restored) == 1 })
	c2 := restored[0]
	if c2.Inline || !c2.Recovered || c2.Mode != "回复" || c2.inReplyTo != "m1" ||
		c2.account.ID != "work" || c2.From.Peek() != "别名 <alias@example.org>" ||
		!strings.Contains(c2.To.Peek(), "june@example.org") || c2.Subject.Peek() != "Re: 季度计划" ||
		!strings.Contains(c2.Body.Peek(), "独立回复草稿正文") {
		t.Fatalf("restored reply draft lost thread or identity: %+v mode=%s", c2.values(), c2.Mode)
	}
	if len(a2.Box.Peek().Items) != 0 {
		t.Fatal("restored reply draft should not require the original message in the current list")
	}
	ct2 := ui.NewTester(c2.windowView, 880, 720)
	if c2.WindowTitle() != "恢复草稿 · 回复" || !ct2.HasText("已从本机恢复未发送的草稿，继续编辑后会自动保存。") ||
		!ct2.HasText("独立回复草稿正文") {
		t.Fatal(ct2.Texts())
	}
	if err := ct2.Click("正文"); err != nil {
		t.Fatal(err, ct2.Texts())
	}
	ct2.Type(" 已继续编辑")
	if !strings.Contains(c2.Body.Peek(), "已继续编辑") {
		t.Fatal("restored reply is not editable")
	}
	checkClean(t, main2, ct2)
	c2.requestClose()
	ct2.Frame()
	if !ct2.HasText("放弃未发送的邮件？") {
		t.Fatal("restored reply should ask before closing", ct2.Texts())
	}
	click(ct2, "放弃并关闭")
	waitUI(t, main2, "discarding restored reply should delete its draft", func() bool {
		_, err := disk2.Draft(context.Background(), saved.ID)
		return errors.Is(err, sql.ErrNoRows)
	})
	ct2.Close()
	main2.Close()
	a2.stopDrafts()
	if err := disk2.Close(); err != nil {
		t.Fatal(err)
	}
}

func seedLocalDraft(t *testing.T, disk *storage.Cache, cfg mc.Config, accountID, senderID, mode string) storage.Draft {
	t.Helper()
	ac, ok := cfg.AccountByID(accountID)
	if !ok {
		t.Fatalf("missing seed account %s", accountID)
	}
	var sender acct.Identity
	found := false
	for _, identity := range cfg.Senders(ac) {
		if identity.ID == senderID {
			sender, found = identity, true
			break
		}
	}
	if !found {
		t.Fatalf("missing seed sender %s", senderID)
	}
	saved, err := disk.SaveDraft(context.Background(), storage.Draft{
		AccountID: ac.ID, SenderID: sender.ID,
		AccountSignature: drafts.AccountSignature(ac), SenderSignature: drafts.SenderSignature(sender),
		Mode: mode, To: "friend@example.org", Cc: "team@example.org", Bcc: "hidden@example.org",
		Subject: "需要恢复的草稿", Body: "保留的正文内容\n第二行",
		Attachments: []mail.Attachment{{Name: "plan.txt", Data: []byte("synthetic plan")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestDraftRecoveryWithMissingOrChangedIdentity(t *testing.T) {
	t.Run("deleted sender requires a new choice", func(t *testing.T) {
		dir := t.TempDir()
		cfg1, ac, alias := draftTestConfig()
		seedDisk, err := storage.Open(dir, testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedLocalDraft(t, seedDisk, cfg1, ac.ID, alias.ID, "写邮件")
		if err := seedDisk.Close(); err != nil {
			t.Fatal(err)
		}
		cfg2 := mc.Config{Accounts: append([]acct.Account(nil), cfg1.Accounts...)}
		a, disk := openDraftTestApp(t, dir, cfg2)
		defer disk.Close()
		a.Locked.Set(true)
		var restored []*composer
		a.openComposer = func(c *composer) { restored = append(restored, c) }
		main := ui.NewTester(a.start, 1200, 750)
		waitUI(t, main, "draft with deleted sender should still restore", func() bool { return len(restored) == 1 })
		c := restored[0]
		if !c.Recovered || c.From.Peek() != chooseSenderLabel ||
			c.Subject.Peek() != saved.Subject || c.Body.Peek() != saved.Body ||
			!sameDraftAttachments(*c.Attachments.Peek(), saved.Attachments) {
			t.Fatalf("deleted sender silently applied or lost content: from=%q values=%+v", c.From.Peek(), c.values())
		}
		if !strings.Contains(c.identityIssueValue(c.From.Peek()), "原发件身份已删除") {
			t.Fatal(c.identityIssueValue(c.From.Peek()))
		}
		ct := ui.NewTester(c.windowView, 880, 720)
		if !ct.HasText("原发件身份已删除，请重新选择发件身份或放弃此草稿。") ||
			!ct.HasText("保留的正文内容") || !ct.HasText("plan.txt") {
			t.Fatal(ct.Texts())
		}
		if err := ct.Click("发件人"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		if err := ct.Click("工作邮箱 <work@example.org>"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		if c.From.Peek() != "工作邮箱 <work@example.org>" || c.identityIssueValue(c.From.Peek()) != "" ||
			ct.HasText("原发件身份已删除，请重新选择发件身份或放弃此草稿。") {
			t.Fatalf("reselecting a sender did not clear the warning: %q", c.From.Peek())
		}
		ac2, identity, ok := c.senderSelection()
		if !ok || ac2.ID != ac.ID || identity.ID != ac.ID {
			t.Fatalf("wrong replacement identity: %+v %+v %v", ac2, identity, ok)
		}
		checkClean(t, main, ct)
		c.requestClose()
		ct.Frame()
		if err := ct.Click("放弃并关闭"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, main, "discarding recovered draft should delete it", func() bool {
			_, err := disk.Draft(context.Background(), saved.ID)
			return errors.Is(err, sql.ErrNoRows)
		})
		ct.Close()
		main.Close()
		a.stopDrafts()
	})

	t.Run("modified sender requires a new choice", func(t *testing.T) {
		dir := t.TempDir()
		cfg1, ac, alias := draftTestConfig()
		seedDisk, err := storage.Open(dir, testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedLocalDraft(t, seedDisk, cfg1, ac.ID, alias.ID, "全部回复")
		if err := seedDisk.Close(); err != nil {
			t.Fatal(err)
		}
		cfg2 := cfg1
		cfg2.Identities = append([]acct.Identity(nil), cfg1.Identities...)
		cfg2.Identities[0].Email = "alias-new@example.org"
		a, disk := openDraftTestApp(t, dir, cfg2)
		defer disk.Close()
		a.Locked.Set(true)
		var restored []*composer
		a.openComposer = func(c *composer) { restored = append(restored, c) }
		main := ui.NewTester(a.start, 1200, 750)
		waitUI(t, main, "draft with modified sender should restore", func() bool { return len(restored) == 1 })
		c := restored[0]
		if c.From.Peek() != chooseSenderLabel || !strings.Contains(c.identityIssueValue(c.From.Peek()), "原发件身份已修改") ||
			c.Body.Peek() != saved.Body || !sameDraftAttachments(*c.Attachments.Peek(), saved.Attachments) {
			t.Fatalf("modified sender silently applied or lost content: %+v", c.values())
		}
		ct := ui.NewTester(c.windowView, 880, 720)
		if !ct.HasText("原发件身份已修改，请重新选择发件身份或放弃此草稿。") || !ct.HasText("保留的正文内容") {
			t.Fatal(ct.Texts())
		}
		checkClean(t, main, ct)
		c.requestClose()
		ct.Frame()
		if err := ct.Click("放弃并关闭"); err != nil {
			t.Fatal(err)
		}
		waitUI(t, main, "discarding modified-sender draft should delete it", func() bool {
			_, err := disk.Draft(context.Background(), saved.ID)
			return errors.Is(err, sql.ErrNoRows)
		})
		ct.Close()
		main.Close()
		a.stopDrafts()
	})

	t.Run("deleted account can reselect another account", func(t *testing.T) {
		dir := t.TempDir()
		cfg1, ac, alias := draftTestConfig()
		seedDisk, err := storage.Open(dir, testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedLocalDraft(t, seedDisk, cfg1, ac.ID, alias.ID, "写邮件")
		if err := seedDisk.Close(); err != nil {
			t.Fatal(err)
		}
		other := acct.Account{
			ID: "side", Name: "乙邮箱", Email: "side@example.org",
			Incoming: acct.Endpoint{Host: "imap.side.example", Port: "993", Username: "side@example.org", Security: "TLS"},
			Outgoing: acct.Endpoint{Host: "smtp.side.example", Port: "465", Username: "side@example.org", Security: "TLS"},
		}
		cfg2 := mc.Config{Accounts: []acct.Account{other}}
		a, disk := openDraftTestApp(t, dir, cfg2)
		defer disk.Close()
		a.Locked.Set(true)
		var restored []*composer
		a.openComposer = func(c *composer) { restored = append(restored, c) }
		main := ui.NewTester(a.start, 1200, 750)
		waitUI(t, main, "draft with deleted account should restore", func() bool { return len(restored) == 1 })
		c := restored[0]
		if c.From.Peek() != chooseSenderLabel || !strings.Contains(c.identityIssueValue(c.From.Peek()), "原邮箱账户已删除") ||
			c.Body.Peek() != saved.Body || !sameDraftAttachments(*c.Attachments.Peek(), saved.Attachments) ||
			len(c.Labels.Peek()) != 1 || !strings.Contains(c.Labels.Peek()[0], "乙邮箱") {
			t.Fatalf("deleted account recovery offered or applied the wrong identity: labels=%v values=%+v", c.Labels.Peek(), c.values())
		}
		ct := ui.NewTester(c.windowView, 880, 720)
		if !ct.HasText("原邮箱账户已删除，请重新选择发件身份或放弃此草稿。") || !ct.HasText("保留的正文内容") {
			t.Fatal(ct.Texts())
		}
		if err := ct.Click("发件人"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		if err := ct.Click(c.Labels.Peek()[0]); err != nil {
			t.Fatal(err, ct.Texts())
		}
		account, identity, ok := c.senderSelection()
		if !ok || account.ID != other.ID || identity.ID != other.ID || c.identityIssueValue(c.From.Peek()) != "" {
			t.Fatalf("replacement account not selected: %+v %+v %v", account, identity, ok)
		}
		var sent sendCall
		a.deliverMail = func(ctx context.Context, acc acct.Account, i acct.Identity, d mail.Draft) (string, []byte, error, error) {
			sent = sendCall{acc, i, d}
			return "", nil, nil, nil
		}
		if err := ct.Click("发送"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, ct, "recovered draft should send with the reselected account", func() bool { return c.Editor.Closed() })
		if sent.account.ID != other.ID || sent.identity.ID != other.ID || sent.draft.Subject != saved.Subject {
			t.Fatalf("sent with wrong account or content: %+v", sent)
		}
		waitUI(t, main, "successful send should delete recovered draft", func() bool {
			_, err := disk.Draft(context.Background(), saved.ID)
			return errors.Is(err, sql.ErrNoRows)
		})
		checkClean(t, main, ct)
		ct.Close()
		main.Close()
		a.stopDrafts()
	})

	t.Run("modified account requires a new choice", func(t *testing.T) {
		dir := t.TempDir()
		cfg1, ac, alias := draftTestConfig()
		seedDisk, err := storage.Open(dir, testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedLocalDraft(t, seedDisk, cfg1, ac.ID, alias.ID, "写邮件")
		if err := seedDisk.Close(); err != nil {
			t.Fatal(err)
		}
		cfg2 := cfg1
		cfg2.Accounts = append([]acct.Account(nil), cfg1.Accounts...)
		cfg2.Accounts[0].Outgoing.Host = "smtp-new.example.org"
		a, disk := openDraftTestApp(t, dir, cfg2)
		defer disk.Close()
		a.Locked.Set(true)
		var restored []*composer
		a.openComposer = func(c *composer) { restored = append(restored, c) }
		main := ui.NewTester(a.start, 1200, 750)
		waitUI(t, main, "draft with modified account should restore", func() bool { return len(restored) == 1 })
		c := restored[0]
		if c.From.Peek() != chooseSenderLabel || !strings.Contains(c.identityIssueValue(c.From.Peek()), "原邮箱账户设置已修改") ||
			c.Body.Peek() != saved.Body || !sameDraftAttachments(*c.Attachments.Peek(), saved.Attachments) {
			t.Fatalf("modified account silently applied or lost content: %+v", c.values())
		}
		ct := ui.NewTester(c.windowView, 880, 720)
		if !ct.HasText("原邮箱账户设置已修改，请重新选择发件身份或放弃此草稿。") || !ct.HasText("保留的正文内容") {
			t.Fatal(ct.Texts())
		}
		checkClean(t, main, ct)
		c.requestClose()
		ct.Frame()
		if err := ct.Click("放弃并关闭"); err != nil {
			t.Fatal(err)
		}
		waitUI(t, main, "discarding modified-account draft should delete it", func() bool {
			_, err := disk.Draft(context.Background(), saved.ID)
			return errors.Is(err, sql.ErrNoRows)
		})
		ct.Close()
		main.Close()
		a.stopDrafts()
	})

	t.Run("deleted account with no accounts left", func(t *testing.T) {
		dir := t.TempDir()
		cfg1, ac, alias := draftTestConfig()
		seedDisk, err := storage.Open(dir, testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedLocalDraft(t, seedDisk, cfg1, ac.ID, alias.ID, "写邮件")
		if err := seedDisk.Close(); err != nil {
			t.Fatal(err)
		}
		a, disk := openDraftTestApp(t, dir, mc.Config{})
		defer disk.Close()
		a.Locked.Set(true)
		var restored []*composer
		a.openComposer = func(c *composer) { restored = append(restored, c) }
		main := ui.NewTester(a.start, 1200, 750)
		waitUI(t, main, "orphaned draft should still open without accounts", func() bool { return len(restored) == 1 })
		c := restored[0]
		if c.From.Peek() != chooseSenderLabel || len(c.Labels.Peek()) != 0 ||
			!strings.Contains(c.identityIssueValue(c.From.Peek()), "原邮箱账户已删除") ||
			c.Body.Peek() != saved.Body || !sameDraftAttachments(*c.Attachments.Peek(), saved.Attachments) {
			t.Fatalf("orphaned draft lost content or identity warning: labels=%v values=%+v", c.Labels.Peek(), c.values())
		}
		ct := ui.NewTester(c.windowView, 880, 720)
		if !ct.HasText("原邮箱账户已删除，请重新选择发件身份或放弃此草稿。") || !ct.HasText("保留的正文内容") {
			t.Fatal(ct.Texts())
		}
		checkClean(t, main, ct)
		c.requestClose()
		ct.Frame()
		if err := ct.Click("放弃并关闭"); err != nil {
			t.Fatal(err, ct.Texts())
		}
		waitUI(t, main, "discarding orphaned draft should delete it", func() bool {
			_, err := disk.Draft(context.Background(), saved.ID)
			return errors.Is(err, sql.ErrNoRows)
		})
		ct.Close()
		main.Close()
		a.stopDrafts()
	})
}
