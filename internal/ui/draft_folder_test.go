package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestAccountDraftsWithServerFolder(t *testing.T) {
	first := account.Account{ID: "one", Name: "工作"}
	second := account.Account{ID: "two", Name: "个人"}
	fs := []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "drafts-remote", Role: mail.RoleDrafts, Selectable: true}}
	st := NewState(&mc.Config{Accounts: []account.Account{first, second}}, &Mailbox{Account: first, Folder: "INBOX", Folders: fs})
	draft := LocalDraft{AccountID: first.ID, ID: "a", Mode: "写邮件", Subject: "新项目", To: "team@example.org"}
	other := LocalDraft{AccountID: second.ID, ID: "b", Mode: "回复", Subject: "个人安排"}
	st.LocalDrafts.Set([]LocalDraft{draft, other})
	var opened string
	v := NewView(st, Actions{OpenFolder: func(a account.Account, id string) {
		if a.ID != first.ID || id != "drafts-remote" {
			t.Fatalf("wrong remote folder %s/%s", a.ID, id)
		}
		st.Box.Set(&Mailbox{Account: first, Folder: id, Folders: fs, Items: []mail.Summary{{Subject: "云端草稿", UID: 13, Validity: 2}}})
	}, OpenLocalDraft: func(id string) { opened = id }})
	tt := ui.NewTester(v.Root, 1210, 720)
	defer tt.Close()
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	if tt.HasText("新项目") || tt.HasText("本地草稿") {
		t.Fatal(tt.Texts())
	}
	click("草稿箱")
	if !tt.HasText("云端草稿") || !tt.HasText("新项目") || tt.HasText("个人安排") || !tt.HasText("仅在本机") {
		t.Fatal(tt.Texts())
	}
	click("继续编辑 新项目")
	if opened != "a" || st.Chosen.Peek().UID != 0 {
		t.Fatal(opened, st.Chosen.Peek())
	}
	draft.Subject = "主题已更新"
	st.LocalDrafts.Set([]LocalDraft{draft, other})
	tt.Frame()
	if tt.HasText("新项目") || !tt.HasText("主题已更新") {
		t.Fatal(tt.Texts())
	}
	st.Search.Set(&SearchView{Query: "无匹配"})
	tt.Frame()
	if tt.HasText("主题已更新") {
		t.Fatal(tt.Texts())
	}
	st.Search.Set(nil)
	st.Box.Set(&Mailbox{Account: second, Folder: "drafts-remote", Folders: fs})
	tt.Frame()
	if tt.HasText("主题已更新") || tt.HasText("当前文件夹为空") || !tt.HasText("个人安排") {
		t.Fatal(tt.Texts())
	}
	click("继续编辑 个人安排")
	if opened != "b" {
		t.Fatal(opened)
	}
	st.LocalDrafts.Set([]LocalDraft{draft})
	tt.Frame()
	if tt.HasText("个人安排") || !tt.HasText("当前文件夹为空") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestDraftsWithoutServerFolder(t *testing.T) {
	ac := account.Account{ID: "one", Name: "工作"}
	st := NewState(&mc.Config{Accounts: []account.Account{ac}}, &Mailbox{Account: ac, Folder: "INBOX"})
	st.LocalDrafts.Set([]LocalDraft{{AccountID: ac.ID, ID: "a", Mode: "转发", Subject: "附件"}, {AccountID: "two", ID: "b", Subject: "其他账户"}})
	var opened string
	v := NewView(st, Actions{OpenLocalDraft: func(id string) { opened = id }})
	tt := ui.NewTester(v.Root, 1210, 720)
	defer tt.Close()
	tt.SetSystemMenus(true)
	for _, label := range []string{"草稿箱", "工作 的目录"} {
		path := []string{"附件 · 转发"}
		if label != "草稿箱" {
			path = append([]string{"草稿箱"}, path...)
			st.SideCollapsed.Set(true)
			tt.Advance(time.Second)
		}
		opened = ""
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		if err := tt.ChooseMenuItem(path...); err != nil || opened != "a" {
			t.Fatal(err, opened, tt.Menu())
		}
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
