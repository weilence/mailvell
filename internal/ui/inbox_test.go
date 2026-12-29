package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestNativeThreadsAndExplicitSearch(t *testing.T) {
	ac := mc.Account{ID: "one", Grant: mailauth.Grant{ID: "test", Provider: mailauth.Google}}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{
		{UID: 1, Validity: 1, RemoteThread: "a", Subject: "First"},
		{UID: 2, Validity: 1, RemoteThread: "a", Subject: "Second", MessageID: "parent"},
		{UID: 3, Validity: 1, RemoteThread: "b", Subject: "Third", Parent: "parent"},
	}}
	if groups := box.threads(); len(groups) != 2 || len(groups[0]) != 2 {
		t.Fatal(groups)
	}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	var query string
	v := NewView(state, Actions{SearchRemote: func(q string) { query = q }})
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 380, 620)
	defer tt.Close()
	state.Query.Set("from:team")
	state.Search.Set(&SearchView{Query: "from:team"})
	tt.Frame()
	if query != "" {
		t.Fatal("sent query without consent")
	}
	if err := tt.Click("在 Gmail 中搜索当前标签"); err != nil || query != "from:team" {
		t.Fatal(err, query)
	}
	state.Search.Set(&SearchView{Remote: true, Total: 1, Items: box.Items[:1]})
	tt.Frame()
	if !tt.HasText("Gmail 搜索 · 找到 1 封") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestGmailIMAPSidebar(t *testing.T) {
	ac := mc.Account{ID: "one", Incoming: mc.Endpoint{Host: "imap.gmail.com"}}
	box := &Mailbox{Account: ac, Folder: "INBOX"}
	var list []*imap.ListData
	for _, path := range []string{"INBOX", "[Gmail]", "[Gmail]/已发邮件", "[Gmail]/草稿", "[Gmail]/已删除邮件", "[Gmail]/重要", "[Google Mail]/All Mail", "[Gmail]/Spam", "Projects/Work"} {
		list = append(list, &imap.ListData{Mailbox: path, Delim: '/'})
	}
	box.Folders = mc.IMAPFolders(ac.Incoming.Host, list)
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	var opened string
	v := NewView(state, Actions{OpenFolder: func(_ mc.Account, path string) { opened = path }})
	tt := ui.NewTester(func() { v.windowTheme(); v.sidebar() }, 240, 600)
	for _, label := range []string{"收件箱", "已发送", "草稿箱", "已删除", "重要邮件", "所有邮件", "垃圾邮件", "Projects"} {
		if !tt.HasText(label) {
			t.Fatal(label, tt.Texts())
		}
	}
	if tt.HasText("[Gmail]") || tt.HasText("[Gmail]/草稿") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("草稿箱"); err != nil || opened != "[Gmail]/草稿" {
		t.Fatal(opened, err)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	if list[2].Mailbox != "[Gmail]/已发邮件" {
		t.Fatal("modified server folders")
	}
	if canMove(&Mailbox{Account: ac, Folder: "INBOX", Folders: mc.IMAPFolders(ac.Incoming.Host, list[:2])}) {
		t.Fatal("Gmail container offered as a destination")
	}
}

func TestInboxLabels(t *testing.T) {
	labels := FolderLabels([]mc.Folder{{Name: "Archive"}, {Name: "归档"}, {Name: "INBOX"}, {Name: "Drafts-Server", Role: mc.RoleDrafts}, {Name: "Team/Updates"}})
	for path, want := range map[string]string{"Archive": "Archive", "归档": "归档", "INBOX": "收件箱", "Drafts-Server": "草稿箱", "Team/Updates": "Team/Updates"} {
		if labels[path] != want {
			t.Errorf("%s displayed as %s", path, labels[path])
		}
	}
	now := time.Date(2026, 1, 1, 10, 5, 0, 0, time.Local)
	for days, want := range map[int]string{0: "10:05", -1: "昨天", -2: "2025/12/30", 1: "1月2日"} {
		if got := ListDate(now.AddDate(0, 0, days), now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestMessageListRefreshOnScroll(t *testing.T) {
	account := mc.Account{ID: "test"}
	box := &Mailbox{Account: account, Folder: "INBOX", Items: make([]mc.Summary, 24)}
	for i := range box.Items {
		box.Items[i].UID = imap.UID(i + 1)
	}
	state := NewState(&mc.Config{}, box)
	refreshes := 0
	v := NewView(state, Actions{Sync: func(more bool) {
		if more {
			t.Fatal("unexpected pagination")
		}
		refreshes++
	}})
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 360, 600)
	list, ok := tt.Find("邮件列表")
	if !ok || tt.HasExactText("刷新") {
		t.Fatal(tt.Texts())
	}
	at := list.Center()
	tt.SendScroll(at, ui.ScrollEvent{DY: 120, Precise: true})
	tt.SendScroll(at, ui.ScrollEvent{DY: -40, Precise: true})
	if refreshes != 0 || state.ListScroll.Y() != 80 {
		t.Fatal("normal scrolling", refreshes, state.ListScroll.Y())
	}
	tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	tt.SendScroll(at, ui.ScrollEvent{DY: -120, Precise: true, Phase: ui.ScrollMoved})
	if refreshes != 0 || state.ListScroll.Y() != 0 {
		t.Fatal("reaching the top", refreshes, state.ListScroll.Y())
	}
	for range 3 {
		tt.SendScroll(at, ui.ScrollEvent{DY: -20, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	tt.SendScroll(at, ui.ScrollEvent{DY: -30, Precise: true, Momentum: true})
	if refreshes != 1 {
		t.Fatal("expected one refresh for the touchpad gesture", refreshes)
	}
	state.Search.Set(&SearchView{})
	tt.Frame()
	tt.Scroll(at, 0, -40)
	if refreshes != 1 {
		t.Fatal("search scrolling triggered a refresh")
	}
	state.Search.Set(nil)
	state.Box.Set(&Mailbox{Account: account, Folder: "INBOX"})
	tt.Frame()
	tt.Scroll(at, 0, -40)
	tt.Scroll(at, 0, -40)
	if refreshes != 2 {
		t.Fatal("expected one wheel refresh on the empty list", refreshes)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestRefreshKeepsListInPlace(t *testing.T) {
	box := &Mailbox{
		Account: mc.Account{ID: "test"}, Folder: "INBOX",
		Items: []mc.Summary{{UID: 1, Subject: "已加载邮件"}},
	}
	for _, reducedMotion := range []bool{false, true} {
		name := "animated"
		if reducedMotion {
			name = "reduced motion"
		}
		t.Run(name, func(t *testing.T) {
			state := NewState(&mc.Config{}, box)
			v := NewView(state, Actions{Sync: func(bool) { state.RefreshRequest.Set(1) }})
			tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 360, 600)
			tt.SetReduceMotion(reducedMotion)
			list := func() ui.Rect {
				r, ok := tt.Find("邮件列表")
				if !ok {
					t.Fatal(tt.Texts())
				}
				return r
			}
			before := list()
			tt.Scroll(before.Center(), 0, -40)
			tt.Advance(80 * time.Millisecond)
			if state.RefreshRequest.Peek() == 0 || list() != before {
				t.Fatal("refresh did not start in place", tt.Texts())
			}
			tt.Advance(120 * time.Millisecond)
			if list() != before || tt.HasExactText("正在刷新邮件…") {
				t.Fatal("refresh moved list", tt.Texts())
			}
			state.RefreshRequest.Set(0)
			tt.Frame()
			tt.Advance(160 * time.Millisecond)
			if list() != before || tt.HasExactText("正在刷新邮件…") || !tt.HasExactText("已加载邮件") {
				t.Fatal(before, list(), tt.Texts())
			}
			if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
				t.Fatal(tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

func TestCompactSidebarRowsKeepTheirBackgroundOnHover(t *testing.T) {
	account := mc.Account{ID: "test", Name: "工作邮箱"}
	second := mc.Account{ID: "other", Name: "个人邮箱"}
	box := &Mailbox{Account: account, Folder: "INBOX", Folders: []mc.Folder{
		{Name: "INBOX", Selectable: true}, {Name: "Projects", Selectable: true},
	}}
	state := NewState(&mc.Config{Accounts: []mc.Account{account, second}}, box)
	v := NewView(state, Actions{})
	tt := ui.NewTester(func() {
		v.windowTheme()
		v.sidebar()
	}, 220, 500)
	bounds := func(label string) ui.Rect {
		t.Helper()
		row, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatal(label, tt.Texts())
		}
		return row.Bounds
	}
	inbox, projects, personal := bounds("收件箱"), bounds("Projects"), bounds("个人邮箱")
	if projects.Y-inbox.Y >= 36 || projects.Y-inbox.Y < inbox.H || personal.Y-projects.Y <= projects.Y-inbox.Y {
		t.Fatal("expected compact folders and space between accounts", inbox, projects, personal)
	}

	background := func(row ui.Rect) ui.Point {
		return ui.Point{X: row.X + row.W - 28, Y: row.Center().Y}
	}
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		for _, label := range []string{"工作邮箱", "收件箱", "Projects"} {
			tt.MoveTo(ui.Point{})
			p := background(bounds(label))
			before := tt.Image().RGBAAt(int(p.X), int(p.Y))
			if err := tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			if after := tt.Image().RGBAAt(int(p.X), int(p.Y)); after != before {
				t.Errorf("%s changed background on hover (dark=%t): %v to %v", label, dark, before, after)
			}
		}
		inboxPoint, projectsPoint := background(inbox), background(projects)
		frame := tt.Image()
		if frame.RGBAAt(int(inboxPoint.X), int(inboxPoint.Y)) == frame.RGBAAt(int(projectsPoint.X), int(projectsPoint.Y)) {
			t.Errorf("the selected folder has no visible background (dark=%t)", dark)
		}
	}
	if err := tt.Focus("Projects"); err != nil || !tt.Focused("Projects") {
		t.Fatal("folder row should be keyboard focusable", err)
	}
	state.TextSize.Set(TextSizeLargest)
	tt.Frame()
	if bounds("Projects").H < projects.H {
		t.Fatal("large text must fit the row")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
