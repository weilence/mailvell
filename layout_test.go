package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestLayoutRestart(t *testing.T) {
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json")}
	cfg := mc.Config{Accounts: []mc.Account{{ID: "work", Name: "工作"}, {ID: "home", Name: "个人"}}}
	a := newApp(st, cfg)
	a.directories["home"] = []mc.Folder{{Name: "Personal", Selectable: true}}
	tt := ui.NewTester(a.view, 1280, 820)
	if err := tt.Click("展开个人"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Personal") || !tt.HasText("折叠工作") || a.box.Peek().Account.ID != "work" || a.cancel != nil {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("折叠工作"); err != nil || !tt.HasText("Personal") || !tt.HasText("展开工作") {
		t.Fatal(err, tt.Texts())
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
	if a.sideWidth.Peek() != defaultSide+48 || a.listWidth.Peek() != defaultList+48 {
		t.Fatal("divider drag", a.sideWidth.Peek(), a.listWidth.Peek())
	}
	if err := a.saveLayout(); err != nil {
		t.Fatal(err)
	}
	reopened := newApp(st, cfg)
	reopened.loadLayout()
	if reopened.sideWidth.Peek() != a.sideWidth.Peek() || reopened.listWidth.Peek() != a.listWidth.Peek() {
		t.Fatal("lost widths")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestPendingNoticeSurvivesRefresh(t *testing.T) {
	a := newApp(mc.Store{}, mc.Config{})
	a.pending.Set(&copyJob{id: "test"})
	tt := ui.NewTester(a.view, 1080, 700)
	a.status.Set("同步完成")
	tt.Frame()
	if !tt.HasText("已发送，归档待确认") || !tt.HasText("仅重试归档") {
		t.Fatal(tt.Texts())
	}
	a.pending.Set(nil)
	tt.Frame()
	if tt.HasText("仅重试归档") || len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Texts(), tt.Untracked(), tt.StaticEffects())
	}
}
