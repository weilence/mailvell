package ui

import (
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	imapadapter "github.com/weilence/mailvell/internal/protocol/imap"
)

func TestNativeThreadsAndExplicitSearch(t *testing.T) {
	ac := acct.Account{ID: "one", Grant: oauth.Grant{ID: "test", Provider: oauth.Google}}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{
		{UID: 1, Validity: 1, RemoteThread: "a", Subject: "First"},
		{UID: 2, Validity: 1, RemoteThread: "a", Subject: "Second", MessageID: "parent"},
		{UID: 3, Validity: 1, RemoteThread: "b", Subject: "Third", Parent: "parent"},
	}}
	if groups := box.threads(); len(groups) != 2 || len(groups[0]) != 2 {
		t.Fatal(groups)
	}
	state := NewState(&mc.Config{Accounts: []acct.Account{ac}}, box)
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
	ac := acct.Account{ID: "one", Incoming: acct.Endpoint{Host: "imap.gmail.com"}}
	box := &Mailbox{Account: ac, Folder: "INBOX"}
	var list []*imap.ListData
	for _, path := range []string{"INBOX", "[Gmail]", "[Gmail]/已发邮件", "[Gmail]/草稿", "[Gmail]/已删除邮件", "[Gmail]/重要", "[Google Mail]/All Mail", "[Gmail]/Spam", "Projects/Work"} {
		list = append(list, &imap.ListData{Mailbox: path, Delim: '/'})
	}
	box.Folders = imapadapter.IMAPFolders(ac.Incoming.Host, list)
	state := NewState(&mc.Config{Accounts: []acct.Account{ac}}, box)
	var opened string
	v := NewView(state, Actions{OpenFolder: func(_ acct.Account, path string) { opened = path }})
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
	if canMove(&Mailbox{Account: ac, Folder: "INBOX", Folders: imapadapter.IMAPFolders(ac.Incoming.Host, list[:2])}) {
		t.Fatal("Gmail container offered as a destination")
	}
}

func TestInboxLabels(t *testing.T) {
	labels := FolderLabels([]mail.Folder{{Name: "Archive"}, {Name: "归档"}, {Name: "INBOX"}, {Name: "Drafts-Server", Role: mail.RoleDrafts}, {Name: "Team/Updates"}})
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

func TestLocalFolderReadDefersEmptyMessage(t *testing.T) {
	box := &Mailbox{Account: acct.Account{ID: "test"}, Folder: "INBOX"}
	state := NewState(&mc.Config{}, box)
	v := NewView(state, Actions{})
	state.LocalFolderLoading.Set(true)
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 480, 720)
	defer tt.Close()
	tt.Advance(time.Second)
	if tt.HasText("当前文件夹为空") || tt.HasText("正在刷新邮件…") {
		t.Fatal(tt.Texts())
	}
	state.LocalFolderLoading.Set(false)
	tt.Frame()
	if !tt.HasText("当前文件夹为空") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestInitialSyncUsesRefreshHeader(t *testing.T) {
	box := &Mailbox{Account: acct.Account{ID: "test"}, Folder: "STARRED"}
	state := NewState(&mc.Config{}, box)
	v := NewView(state, Actions{Sync: func(bool) { t.Fatal("duplicate refresh") }})
	tt := ui.NewTester(func() {
		v.messageList(v.threadGroups(), nil)
		v.emptyReader()
	}, 480, 720)
	defer tt.Close()
	state.StatusKind.Set(StatusSyncing)
	tt.Frame()
	tt.Advance(time.Second)
	if !tt.HasExactText("正在刷新邮件…") || tt.HasText("正在同步") || tt.HasText("当前文件夹为空") {
		t.Fatal(tt.Texts())
	}
	list, ok := tt.Find("邮件列表")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.Scroll(list.Center(), 0, -40)
	cached := *box
	cached.Items = []mail.Summary{{UID: 1, Subject: "缓存邮件"}}
	state.Box.Set(&cached)
	tt.Frame()
	tt.Advance(time.Second)
	if tt.HasText("正在刷新邮件…") || !tt.HasText("缓存邮件") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestMessageListRefreshOnScroll(t *testing.T) {
	account := acct.Account{ID: "test"}
	box := &Mailbox{Account: account, Folder: "INBOX", Items: make([]mail.Summary, 24)}
	for i := range box.Items {
		box.Items[i].UID = mail.LocalID(i + 1)
	}
	state := NewState(&mc.Config{}, box)
	refreshes := 0
	v := NewView(state, Actions{Sync: func(more bool) {
		if more {
			t.Fatal("unexpected pagination")
		}
		refreshes++
		state.RefreshRequest.Set(uint64(refreshes))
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
	move := func(dy float32) float32 {
		tt.SendScroll(at, ui.ScrollEvent{DY: dy, Precise: true, Phase: ui.ScrollMoved})
		tt.Frame()
		rect, _ := tt.Find("邮件列表")
		return rect.Y - list.Y
	}
	first := move(-30)
	second := move(-30)
	if first <= 0 || second <= first || second-first >= first || refreshes != 0 || !tt.HasExactText("松开刷新") {
		t.Fatal("pull resistance or premature refresh", first, second, refreshes, tt.Texts())
	}
	if move(30) != first || !tt.HasExactText("下拉刷新") {
		t.Fatal("reversing pull", tt.Texts())
	}
	tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	tt.Advance(time.Second)
	if rect, _ := tt.Find("邮件列表"); rect != list || refreshes != 0 {
		t.Fatal("short pull must retract", rect, list, refreshes)
	}
	pull := func() {
		tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
		move(-90)
		if refreshes != 0 {
			t.Fatal("refresh before release")
		}
	}
	pull()
	tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollCanceled})
	tt.Advance(time.Second)
	if rect, _ := tt.Find("邮件列表"); rect != list || refreshes != 0 {
		t.Fatal("cancel must retract", rect, list, refreshes)
	}
	pull()
	tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	tt.SendScroll(at, ui.ScrollEvent{DY: -30, Precise: true, Momentum: true})
	if refreshes != 1 {
		t.Fatal("expected one refresh for the touchpad gesture", refreshes)
	}
	tt.Frame()
	if !tt.HasExactText("正在刷新邮件…") {
		t.Fatal(tt.Texts())
	}
	tt.SendScroll(at, ui.ScrollEvent{DY: -20, Precise: true, Phase: ui.ScrollBegan})
	if refreshes != 1 {
		t.Fatal("duplicate refresh while loading")
	}
	tt.Advance(180 * time.Millisecond)
	tt.SendScroll(at, ui.ScrollEvent{DY: 60, Precise: true})
	if state.ListScroll.Y() <= 0 {
		t.Fatal("refresh blocked list scrolling")
	}
	state.ListScroll.ScrollTo(0, 0)
	state.RefreshRequest.Set(0)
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

func TestRefreshPushesListAndSpringsBack(t *testing.T) {
	box := &Mailbox{
		Account: acct.Account{ID: "test"}, Folder: "INBOX",
		Items: []mail.Summary{{UID: 1, Subject: "已加载邮件"}},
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
			if state.RefreshRequest.Peek() == 0 || list().Y <= before.Y || !tt.HasExactText("正在刷新邮件…") {
				t.Fatal("refresh did not push list down", before, list(), tt.Texts())
			}
			if !reducedMotion {
				state.RefreshRequest.Set(0)
				tt.Frame()
				tt.Advance(90 * time.Millisecond)
				if list().Y <= before.Y {
					t.Fatal("fast response cut off the reveal")
				}
				state.RefreshRequest.Set(2)
				tt.Frame()
			}
			tt.Advance(time.Second)
			badge, ok := tt.Find("刷新提示")
			if !ok || badge.Y != before.Y || badge.Y+badge.H != list().Y || list().Y-before.Y != refreshHeight || list().Y+list().H != before.Y+before.H {
				t.Fatal("expected refresh header above the displaced list", before, badge, list())
			}
			state.RefreshRequest.Set(0)
			tt.Frame()
			tt.Advance(80 * time.Millisecond)
			if !reducedMotion && (list().Y <= before.Y || list().Y >= before.Y+refreshHeight) {
				t.Fatal("missing spring return", list(), before)
			}
			tt.Advance(time.Second)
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
	account := acct.Account{ID: "test", Name: "工作邮箱"}
	second := acct.Account{ID: "other", Name: "个人邮箱"}
	box := &Mailbox{Account: account, Folder: "INBOX", Folders: []mail.Folder{
		{Name: "INBOX", Selectable: true}, {Name: "Projects", Selectable: true},
	}}
	state := NewState(&mc.Config{Accounts: []acct.Account{account, second}}, box)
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

func TestSidebarOnlyCallsAttentionToFailures(t *testing.T) {
	active := acct.Account{ID: "one", Name: "工作"}
	other := acct.Account{ID: "two", Name: "个人", Grant: oauth.Grant{ID: "grant", Provider: oauth.Google}}
	state := NewState(&mc.Config{Accounts: []acct.Account{active, other}}, &Mailbox{Account: active, Folder: "INBOX"})
	var opened string
	v := NewView(state, Actions{OpenAccounts: func(id string) { opened = id }})
	tt := ui.NewTester(v.sidebar, 216, 700)
	defer tt.Close()
	status := state.AccountStatus(other)
	status.Set(SyncStatus{Failed: true})
	tt.Frame()
	if !tt.HasExactText("同步异常") || tt.HasText("授权失效") {
		t.Fatal(tt.Texts())
	}
	state.ExpiredGrants.Add(other.Grant.ID)
	tt.Frame()
	if err := tt.Click("授权失效，重新授权"); err != nil || opened != other.ID {
		t.Fatal(err, opened, tt.Texts())
	}
	state.ExpiredGrants.Delete(other.Grant.ID)
	status.Set(SyncStatus{Mode: "IMAP IDLE", LastCheck: time.Now()})
	tt.Frame()
	if tt.HasText("授权失效") || tt.HasText("同步异常") || tt.HasText("IMAP IDLE") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestPinnedFolderAndCollapsedMenu(t *testing.T) {
	ac := acct.Account{ID: "one", Name: "工作", Email: "team@example.org"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Folders: []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "Review", Selectable: true}}}
	st := NewState(&mc.Config{Accounts: []acct.Account{ac}}, box)
	var opened string
	v := NewView(st, Actions{OpenFolder: func(a acct.Account, name string) { opened = a.ID + "/" + name }})
	tt := ui.NewTester(v.Root, 1220, 730)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	tt.SetSystemMenus(true)
	click("固定到常用")
	click("收件箱 · 工作")
	if opened != "one/INBOX" || len(st.Pinned.Peek()) != 1 {
		t.Fatal(opened, st.Pinned.Peek())
	}
	scope := st.Pinned.Peek()[0].Scope
	click("折叠侧栏")
	tt.Advance(time.Second)
	if r, ok := tt.Find("邮箱导航宽度"); !ok || r.X > slimSide+8 || st.SideWidth.Peek() != DefaultSide {
		t.Fatal("collapse overwrote preference", r, st.SideWidth.Peek())
	}
	click("工作 的目录")
	if err := tt.ChooseMenuItem("Review"); err != nil || opened != "one/Review" {
		t.Fatal(err, opened, tt.Menu())
	}
	click("展开侧栏")
	tt.Advance(time.Second)
	click("从常用移除")
	if r, ok := tt.Find("邮箱导航宽度"); !ok || r.X < DefaultSide-10 || len(st.Pinned.Peek()) != 0 {
		t.Fatal("restore", r, st.Pinned.Peek())
	}
	// Even a long list of pins leaves the account controls and directory usable.
	pins := make([]FolderBranch, 24)
	for i := range pins {
		pins[i] = FolderBranch{Scope: scope, ID: "Folder " + strconv.Itoa(i)}
	}
	st.Pinned.Set(pins)
	tt.Frame()
	if r, ok := tt.Find("常用文件夹"); !ok || r.H > 154 || !tt.HasText("账号管理") || !tt.HasText("Review") {
		t.Fatal(r, tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
