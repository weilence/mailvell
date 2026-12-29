package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestSidebarSurvivesMailboxUpdates(t *testing.T) {
	ac := acct.Account{ID: "one", Name: "工作"}
	other := acct.Account{ID: "two", Name: "个人"}
	fs := []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true}}
	for i := range 40 {
		fs = append(fs, mail.Folder{Name: fmt.Sprintf("Folder %d", i), Selectable: true})
	}
	box := Mailbox{Account: ac, Folder: "INBOX", Folders: fs}
	state := NewState(&mc.Config{Accounts: []acct.Account{ac, other}}, &box)
	var background []mail.Folder
	v := NewView(state, Actions{Folders: func(id string) []mail.Folder {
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
		next.Items = make([]mail.Summary, i)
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
	background = []mail.Folder{{Name: "后台更新", Selectable: true}}
	state.DirectoryRevision.Set(1)
	tt.Frame()
	if !tt.HasExactText("后台更新") || id("归档") != folder {
		t.Fatal("background directory update", tt.Texts())
	}
	next := box
	next.Folders = []mail.Folder{{Name: "新目录", Selectable: true}}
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
	ac := acct.Account{ID: "test", Name: "账号"}
	fs := []mail.Folder{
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
	state := NewState(&mc.Config{Accounts: []acct.Account{ac}}, &Mailbox{Account: ac, Folder: "INBOX", Folders: fs})
	opened := ""
	v := NewView(state, Actions{OpenFolder: func(_ acct.Account, id string) { opened = id }})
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

func TestUnreadCountsFollowGmailViews(t *testing.T) {
	for _, api := range []bool{true, false} {
		fs := []mail.Folder{{Name: "INBOX", CountKnown: true, Unseen: 1}, {Name: "ALL", CountKnown: true, Unseen: 56}, {Name: "STARRED", CountKnown: true, Unseen: 4}, {Name: "Group", CountKnown: true, Unseen: 2}}
		b := Mailbox{Folder: "INBOX", Folders: fs}
		s := mail.Summary{Labels: "INBOX STARRED UNREAD"}
		if api {
			b.Account.Grant = mailauth.Grant{ID: "grant", Provider: mailauth.Google}
		} else {
			s.IMAP = &mail.IMAPLocation{Views: []string{"INBOX", "ALL", "STARRED"}}
		}
		read := s
		read.Seen = true
		b.AdjustUnread(s, read, b.Folder)
		if b.Folders[0].Unseen != 0 || b.Folders[1].Unseen != 55 || b.Folders[2].Unseen != 3 || b.Folders[3].Unseen != 2 || fs[0].Unseen != 1 {
			t.Fatal(api, b.Folders)
		}
		b.AdjustUnread(read, s, b.Folder)
		if !slices.Equal(fs, b.Folders) {
			t.Fatal(api, b.Folders)
		}
	}
}

func TestSidebarScrollbarGutter(t *testing.T) {
	ac := acct.Account{ID: "local", Name: "工作邮箱"}
	const name = "很长的目录名称需要优先为未读数字留出位置"
	box := &Mailbox{Account: ac, Folder: name, Folders: []mail.Folder{{Name: name, Selectable: true, CountKnown: true, Unseen: 12345}}}
	for i := range 30 {
		box.Folders = append(box.Folders, mail.Folder{Name: fmt.Sprintf("Folder %d", i), Selectable: true})
	}
	state := NewState(&mc.Config{Accounts: []acct.Account{ac}}, box)
	v := NewView(state, Actions{})
	tt := ui.NewTester(func() { v.windowTheme(); v.sidebar() }, 180, 420)
	defer tt.Close()
	area, ok := tt.Find("邮箱目录")
	if !ok {
		t.Fatal(tt.Texts())
	}
	for _, label := range []string{ac.Name, name, "12345"} {
		bounds, found := tt.Find(label)
		if !found || bounds.W <= 0 || bounds.X+bounds.W > area.X+area.W-mailScrollbarGutter+1 {
			t.Errorf("%s overlaps scrollbar: %v in %v", label, bounds, area)
		}
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
