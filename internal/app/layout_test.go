package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	view "github.com/weilence/mailvell/internal/ui"
)

func TestLayoutRestart(t *testing.T) {
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := mc.Config{Accounts: []account.Account{{ID: "work", Name: "工作", Email: "work@example.org"}, {ID: "home", Email: "home@example.org"}}}
	a := newApp(st, cfg)
	a.directories["home"] = []mail.Folder{{Name: "Personal", Selectable: true}}
	tt := ui.NewTester(a.view, 1280, 820)
	work, hasWork := tt.AccessByRole(ui.RoleButton, "工作")
	home, hasHome := tt.AccessByRole(ui.RoleButton, "home@example.org")
	if !hasWork || !hasHome || tt.HasExactText("work@example.org") || !strings.HasSuffix(home.Description, "展开文件夹") {
		t.Fatal(tt.Texts(), work, home)
	}
	tt.SetSystemMenus(true)
	tt.RightClickAt(work.Bounds.Center())
	if len(tt.Menu()) != 0 {
		t.Fatal(tt.Menu())
	}
	name, arrow := home.Bounds.Center(), home.Bounds.Center()
	name.X = home.Bounds.X + 12
	arrow.X = home.Bounds.X + home.Bounds.W - 12
	tt.ClickAt(name)
	expanded, _ := tt.AccessByRole(ui.RoleButton, home.Name)
	if !tt.HasText("Personal") || expanded.ID != home.ID || !strings.HasSuffix(expanded.Description, "收起文件夹") {
		t.Fatal(tt.Texts(), expanded)
	}
	tt.ClickAt(arrow)
	if tt.HasText("Personal") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Focus(home.Name); err != nil {
		t.Fatal(err)
	}
	tt.KeyPress(0, ui.KeySpace)
	tt.KeyUp(0, ui.KeySpace)
	if err := tt.Click("工作"); err != nil || !tt.HasText("Personal") {
		t.Fatal(err, tt.Texts())
	}
	collapsed, _ := tt.AccessByRole(ui.RoleButton, work.Name)
	if !strings.HasSuffix(collapsed.Description, "展开文件夹") {
		t.Fatal(collapsed)
	}
	if a.Box.Peek().Account.ID != "work" || a.cancel != nil {
		t.Fatal("toggling folders changed the open mailbox")
	}
	for _, label := range []string{"邮箱导航宽度", "邮件列表宽度"} {
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatal(label, tt.Texts())
		}
		from := rect.Center()
		tt.Drag(from, ui.Point{X: from.X + 48, Y: from.Y})
		tt.Frame()
	}
	if a.SideWidth.Peek() != defaultSide+48 || a.ListWidth.Peek() != defaultList+48 {
		t.Fatal("divider drag", a.SideWidth.Peek(), a.ListWidth.Peek())
	}
	a.Startup.Set(view.ResumeFolder)
	if err := a.saveLayout(); err != nil {
		t.Fatal(err)
	}
	reopened := newApp(st, cfg)
	reopened.loadLayout()
	if reopened.Startup.Peek() != view.ResumeFolder {
		t.Fatal("lost startup setting")
	}
	if reopened.SideWidth.Peek() != a.SideWidth.Peek() || reopened.ListWidth.Peek() != a.ListWidth.Peek() {
		t.Fatal("lost widths")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestSyncDoesNotShiftInbox(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{{ID: "work"}}})
	tt := ui.NewTester(a.view, 1080, 700)
	defer tt.Close()
	before, ok := tt.Find("写邮件")
	if !ok {
		t.Fatal(tt.Texts())
	}
	check := func() {
		t.Helper()
		tt.Frame()
		if after, ok := tt.Find("写邮件"); !ok || after != before {
			t.Fatal("sync shifted layout", before, after)
		}
		if _, ok := tt.Find("同步通知"); ok || tt.HasText("待同步 1 项") || tt.HasText("待同步操作已完成") {
			t.Fatal(tt.Texts())
		}
	}
	a.QueuePending.Set(1)
	a.setStatus(statusSyncing, "正在同步…")
	check()
	a.QueuePending.Set(0)
	a.setStatus(statusPlain, "待同步操作已完成")
	check()
	a.SyncFailed.Set(true)
	a.setStatus(statusSyncFailed, "同步失败")
	check()
	if !tt.HasText("同步未完成") || len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Texts(), tt.Untracked(), tt.StaticEffects())
	}
}

func TestPendingNoticeSurvivesRefresh(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{Accounts: []account.Account{{ID: "work"}}})
	a.Pending.Set(true)
	tt := ui.NewTester(a.view, 1080, 700)
	a.setStatus(statusSyncDone, "同步完成")
	tt.Frame()
	if !tt.HasText("已发送，归档待确认") || !tt.HasText("仅重试归档") {
		t.Fatal(tt.Texts())
	}
	a.Pending.Set(false)
	tt.Frame()
	if tt.HasText("仅重试归档") || len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Texts(), tt.Untracked(), tt.StaticEffects())
	}
}
