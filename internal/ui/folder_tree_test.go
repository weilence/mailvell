package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestSidebarSurvivesMailboxUpdates(t *testing.T) {
	ac := mc.Account{ID: "one", Name: "工作"}
	other := mc.Account{ID: "two", Name: "个人"}
	fs := []mc.Folder{{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true}}
	for i := range 40 {
		fs = append(fs, mc.Folder{Name: fmt.Sprintf("Folder %d", i), Selectable: true})
	}
	box := Mailbox{Account: ac, Folder: "INBOX", Folders: fs}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac, other}}, &box)
	var background []mc.Folder
	v := NewView(state, Actions{Folders: func(id string) []mc.Folder {
		if id == other.ID {
			return background
		}
		return fs
	}})
	state.Expanded[other.ID] = ui.NewSignal(true)
	tt := ui.NewTester(func() { v.windowTheme(); v.sidebar() }, 260, 1900)
	id := func(name string) uint64 {
		t.Helper()
		b, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatal(name, tt.Texts())
		}
		return b.ID
	}
	account, folder := id("工作"), id("归档")
	if err := tt.Focus("归档"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		next := box
		next.Items = make([]mc.Summary, i)
		if i > 2 {
			next.Folder = "Archive"
		}
		next.Folders = slices.Clone(fs)
		next.Folders[1].CountKnown = true
		next.Folders[1].Unseen = uint32(i)
		state.Box.Set(&next)
		tt.Frame()
		if id("工作") != account || id("归档") != folder || !tt.Focused("归档") || !tt.HasExactText(fmt.Sprint(i)) {
			t.Fatal("mailbox update rebuilt controls or lost unread count", i, tt.Texts())
		}
	}
	background = []mc.Folder{{Name: "后台更新", Selectable: true}}
	state.DirectoryRevision.Set(1)
	tt.Frame()
	if !tt.HasExactText("后台更新") || id("归档") != folder {
		t.Fatal("background directory update", tt.Texts())
	}
	next := box
	next.Folders = []mc.Folder{{Name: "新目录", Selectable: true}}
	state.Box.Set(&next)
	tt.Frame()
	if !tt.HasExactText("新目录") || tt.HasExactText("归档") || id("工作") != account {
		t.Fatal("stale folder structure", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestFolderTreeNavigation(t *testing.T) {
	ac := mc.Account{ID: "test", Name: "账号"}
	fs := []mc.Folder{
		{Name: "INBOX", Selectable: true},
		{Name: "group", Display: "分组"},
		{Name: "p", ParentID: "group", Display: "项目", Selectable: true},
		{Name: "a", ParentID: "p", Display: "进度", Selectable: true},
		{Name: "b", ParentID: "group", Display: "进度", Selectable: true},
		{Name: "sync", Display: "同步问题", Selectable: true},
		{Name: "conflict", ParentID: "sync", Display: "冲突", Selectable: true},
	}
	labels := FolderLabels(fs)
	if labels["a"] != "分组 / 项目 / 进度" || labels["b"] != "分组 / 进度" {
		t.Fatal(labels)
	}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, &Mailbox{Account: ac, Folder: "INBOX", Folders: fs})
	opened := ""
	v := NewView(state, Actions{OpenFolder: func(_ mc.Account, id string) { opened = id }})
	tt := ui.NewTester(func() { v.windowTheme(); v.sidebar() }, 260, 580)
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	if tt.HasExactText("冲突") || tt.HasExactText("项目") {
		t.Fatal(tt.Texts())
	}
	click("分组")
	if opened != "" || !tt.HasExactText("项目") {
		t.Fatal("container should only expand", tt.Texts())
	}
	click("项目")
	if opened != "p" {
		t.Fatal("selectable parent did not open")
	}
	click("展开 项目")
	if opened != "p" || state.ExpandedFolders.PeekLen() != 2 {
		t.Fatal("disclosure changed selection", tt.Texts())
	}
	click("分组")
	if tt.HasExactText("进度") {
		t.Fatal("child leaked through collapsed parent")
	}
	click("分组")
	click("收起 项目")
	click("进度")
	if opened != "b" {
		t.Fatal("lost remote ID", opened)
	}
	if err := tt.Focus("展开 同步问题"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeySpace)
	if !tt.HasExactText("冲突") {
		t.Fatal("keyboard disclosure failed", tt.Texts())
	}
	click("冲突")
	if opened != "conflict" {
		t.Fatal(opened)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
