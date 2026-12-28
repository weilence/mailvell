package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func openSettingsWindow(t *testing.T, main *ui.Tester, h *testWindowHost) (*testNativeWindow, *ui.Tester) {
	t.Helper()
	main.SetSystemMenus(true)
	if err := main.Click("设置"); err != nil {
		t.Fatal(err, main.Texts())
	}
	w := h.byTitle("Mailvell 设置")
	if w == nil {
		t.Fatal("settings window was not opened")
	}
	return w, w.testerNow()
}

func openAccountsWindow(t *testing.T, main *ui.Tester, h *testWindowHost) (*testNativeWindow, *ui.Tester) {
	t.Helper()
	main.SetSystemMenus(true)
	if err := main.Click("账号管理"); err != nil {
		t.Fatal(err, main.Texts())
	}
	w := h.byTitle("Mailvell 账号管理")
	if w == nil {
		t.Fatal("account management window was not opened")
	}
	return w, w.testerNow()
}

func openAccountsFor(t *testing.T, main *ui.Tester, h *testWindowHost, accountLabel string) (*testNativeWindow, *ui.Tester) {
	t.Helper()
	openAccountMenu(t, main, accountLabel)
	if err := main.ChooseMenuItem("管理此账号"); err != nil {
		t.Fatal(err, main.Texts())
	}
	w := h.byTitle("Mailvell 账号管理")
	if w == nil {
		t.Fatal("account management window was not opened")
	}
	return w, w.testerNow()
}

func openAccountMenu(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	tt.SetSystemMenus(true)
	r, ok := tt.Find(label)
	if !ok {
		t.Fatal(label, tt.Texts())
	}
	tt.RightClickAt(r.Center())
}
