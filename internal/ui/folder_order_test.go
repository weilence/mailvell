package ui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestLocalFolderReorder(t *testing.T) {
	ac := account.Account{ID: "test", Name: "账号"}
	fs := []mail.Folder{{Name: "INBOX", Selectable: true}, {Name: "A", Selectable: true}, {Name: "B", Selectable: true}, {Name: "B/Child", ParentID: "B", Display: "Child", Selectable: true}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, &Mailbox{Account: ac, Folder: "INBOX", Folders: fs})
	opened := ""
	v := NewView(state, Actions{OpenFolder: func(_ account.Account, id string) { opened = id }})
	tt := ui.NewTester(func() { v.windowTheme(); v.sidebar() }, 260, 580)
	bounds := func(label string) ui.Rect {
		t.Helper()
		b, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatal(label, tt.Texts())
		}
		return b.Bounds
	}
	if err := tt.Click("展开 B"); err != nil {
		t.Fatal(err)
	}
	tt.Drag(bounds("A").Center(), bounds("Child").Center())
	if len(state.FolderOrders.Peek()) != 0 {
		t.Fatal("cross-parent move")
	}
	to := bounds("收件箱").Center()
	to.Y -= 6
	tt.Drag(bounds("B").Center(), to)
	if !(bounds("B").Y < bounds("Child").Y && bounds("Child").Y < bounds("收件箱").Y) || opened != "" {
		t.Fatal("drag should reorder subtree without navigation", tt.Texts(), state.FolderOrders.Peek(), opened)
	}
	orders := state.FolderOrders.Peek()
	if !slices.Equal(orders[0].IDs, []string{"B", "INBOX", "A"}) || fs[0].Name != "INBOX" {
		t.Fatal(orders)
	}
	if err := tt.RightClick("B"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("下移"); err != nil {
		t.Fatal(err)
	}
	if bounds("B").Y < bounds("收件箱").Y || !slices.Equal(orders[0].IDs, []string{"B", "INBOX", "A"}) {
		t.Fatal("menu reorder or snapshot mutation")
	}
	if err := tt.RightClick("A"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("恢复同级默认顺序"); err != nil {
		t.Fatal(err)
	}
	if len(state.FolderOrders.Peek()) != 0 || bounds("A").Y > bounds("B").Y {
		t.Fatal("reset order")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
