package app

import (
	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	view "github.com/weilence/mailvell/internal/ui"
)

const customTitleBar = view.CustomTitleBar

// nativeWindow is the part of a MyGo window the application lifecycle uses.
// The production adapter wraps *mygo.Window; tests substitute a headless
// window that records parent/modal options and drives the same callbacks.
type nativeWindow interface {
	Focus()
	Close()
	Minimize()
	OnClose(func(*mygo.CloseEvent)) func()
	OnClosed(func()) func()
	IsDestroyed() bool
	raw() *mygo.Window
}

type mygoWindow struct{ window *mygo.Window }

func (w *mygoWindow) Focus()                                   { w.window.Focus() }
func (w *mygoWindow) Close()                                   { w.window.Close() }
func (w *mygoWindow) Minimize()                                { w.window.Minimize() }
func (w *mygoWindow) OnClose(fn func(*mygo.CloseEvent)) func() { return w.window.OnClose(fn) }
func (w *mygoWindow) OnClosed(fn func()) func()                { return w.window.OnClosed(fn) }
func (w *mygoWindow) IsDestroyed() bool                        { return w.window.IsDestroyed() }
func (w *mygoWindow) raw() *mygo.Window                        { return w.window }

// windowSpec describes a managed native window. Content is a UI view; the
// production factory wraps it with ui.View, while tests can run it directly.
type windowSpec struct {
	title               string
	width, height       int
	minWidth, minHeight int
	frameless           bool
	stateKey            string
	parent              nativeWindow
	modal               bool
	content             func()
}

func (a *app) createNativeWindow(spec windowSpec) nativeWindow {
	opts := mygo.WindowOptions{
		Title: spec.title, Width: spec.width, Height: spec.height,
		MinWidth: spec.minWidth, MinHeight: spec.minHeight,
		Frameless: spec.frameless, StateKey: spec.stateKey,
		Content: myui.View(spec.content),
	}
	if spec.parent != nil {
		if p := spec.parent.raw(); p != nil {
			opts.Parent = p
			opts.Modal = spec.modal
		}
	}
	window := mygo.NewWindow(opts)
	if spec.frameless {
		if handle := window.NativeHandle(); handle != 0 {
			view.HideWindowBorder(handle)
		}
	}
	return &mygoWindow{window: window}
}

func (a *app) installMenu() {
	if !customTitleBar {
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout}, mygo.Separator(),
				{Label: "设置…", Accelerator: "Cmd+,", Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.openSettings() }},
				mygo.Separator(), {Role: mygo.RoleServices}, mygo.Separator(),
				{Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide}, mygo.Separator(), {Role: mygo.RoleQuit},
			}},
			{Role: mygo.RoleFileMenu}, {Role: mygo.RoleEditMenu}, {Role: mygo.RoleViewMenu}, {Role: mygo.RoleWindowMenu},
		}))
	}
}

func (a *app) openMainWindow() {
	a.prepareMainView()
	w := a.newWindow(windowSpec{
		title: "Mailvell", frameless: customTitleBar, stateKey: "mail",
		width: 1280, height: 820, minWidth: 1080, minHeight: 700,
		content: a.start,
	})
	a.mainWin = w
	w.OnClose(func(e *mygo.CloseEvent) {
		if d := a.InlineDraft.Peek(); d != nil {
			if d.Form.Sending.Peek() {
				e.PreventDefault()
				d.Form.Failure.Set("正在发送邮件，请稍候")
				return
			}
			d.Leave()
		}
	})
	w.OnClosed(func() { a.mainClosed(w) })
}

func (a *app) mainClosed(win nativeWindow) {
	if a.mainWin == win {
		a.mainWin = nil
	}
}

type settingsWindow struct {
	win nativeWindow
}

type accountsWindow struct {
	discard bool
	win     nativeWindow
}

func (a *app) settingsOpen() bool {
	return a.settings != nil && a.settings.win != nil && !a.settings.win.IsDestroyed()
}

func (a *app) accountsOpen() bool {
	return a.accounts != nil && a.accounts.win != nil && !a.accounts.win.IsDestroyed()
}

// openSettings shows the independent general settings window with its three
// categories. Calling it while the window exists only focuses it and keeps
// the category the user was viewing.
func (a *app) openSettings() {
	if a.Locked.Peek() {
		return
	}
	if a.settingsOpen() {
		a.settings.win.Focus()
		return
	}
	a.PrefsOpen.Set(true)
	a.StorageOpen.Set(false)
	a.SyncOpen.Set(false)
	a.PrivacyOpen.Set(false)
	a.NetworkOpen.Set(false)
	win := a.newWindow(windowSpec{
		title: "Mailvell 设置", width: 1000, height: 760,
		minWidth: 880, minHeight: 620,
		parent: a.mainWin, frameless: customTitleBar, content: a.views.SettingsContent(),
	})
	if win == nil || win.IsDestroyed() {
		return
	}
	sw := &settingsWindow{win: win}
	a.settings = sw
	win.OnClosed(func() {
		if a.settings == sw {
			a.settings = nil
		}
		if a.mainWin != nil && !a.mainWin.IsDestroyed() {
			a.mainWin.Focus()
		}
	})
}

func (a *app) closeSettings() {
	if a.settingsOpen() {
		a.settings.win.Close()
	}
}

// openAccounts shows the independent account-management window. An explicit
// account ID selects that account; a generic open keeps the current selection
// or falls back to the inbox account. Repeated opens only focus the window.
func (a *app) openAccounts(id string) {
	if a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	if a.accountsOpen() {
		if id != "" {
			if ac, ok := cfg.AccountByID(id); ok && a.SettingsID.Peek() != ac.ID {
				a.LeaveIdentityEdit()
				a.SettingsID.Set(ac.ID)
			}
		}
		a.accounts.win.Focus()
		return
	}
	if _, ok := cfg.AccountByID(id); !ok {
		id = ""
		if current, ok := cfg.AccountByID(a.Box.Peek().Account.ID); ok {
			id = current.ID
		}
		if id == "" && len(cfg.Accounts) > 0 {
			id = cfg.Accounts[0].ID
		}
	}
	a.LeaveIdentityEdit()
	a.SettingsID.Set(id)
	win := a.newWindow(windowSpec{
		title: "Mailvell 账号管理", width: 1000, height: 760,
		minWidth: 880, minHeight: 620,
		parent: a.mainWin, frameless: customTitleBar, content: a.views.AccountsContent(),
	})
	if win == nil || win.IsDestroyed() {
		return
	}
	aw := &accountsWindow{win: win}
	a.accounts = aw
	win.OnClose(func(e *mygo.CloseEvent) {
		if a.accounts != aw || aw.discard {
			return
		}
		if !a.Authorizing.Peek() && !a.AccountChanges() {
			return
		}
		e.PreventDefault()
		if !a.Locked.Peek() {
			a.ConfirmAccounts.Set(true)
		}
	})
	win.OnClosed(func() {
		if a.accounts == aw {
			a.ConfirmAccounts.Set(false)
			a.LeaveIdentityEdit()
			a.AccountEditors = nil
			a.IdentityEditors = nil
			a.NewAccountEditor = nil
			a.cancelAuthorization()
			a.accounts = nil
		}
		if a.mainWin != nil && !a.mainWin.IsDestroyed() {
			a.mainWin.Focus()
		}
	})
}

func (a *app) discardAccounts() {
	if a.accountsOpen() && !a.Locked.Peek() {
		a.accounts.discard = true
		a.closeAccounts()
	}
}

func (a *app) closeAccounts() {
	if a.accountsOpen() {
		a.accounts.win.Close()
	}
}
