package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// windowRootWithBar is used by the frameless settings and account-management
// windows. The drag strip carries the shared icon, window title and window
// controls; page content starts directly below it.
func (v *View) windowRootWithBar(title string, closeWindow func(), content func()) {
	v.windowTheme()
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		if CustomTitleBar {
			v.auxiliaryWindowBar(title, closeWindow)
		}
		content()
	})
}

// SettingsContent returns the content of the independent settings window.
func (v *View) SettingsContent() func() {
	return func() {
		v.windowRootWithBar("设置", v.actions.CloseSettings, v.settings)
	}
}

// AccountsContent returns the content of the independent account-management
// window.
func (v *View) AccountsContent() func() {
	return func() {
		v.windowRootWithBar("账号管理", v.actions.CloseAccounts, v.accounts)
	}
}
