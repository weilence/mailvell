package app

import (
	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
)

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
	return &mygoWindow{window: mygo.NewWindow(opts)}
}

func (a *app) attachMainWindow(w *mygo.Window) {
	native := &mygoWindow{window: w}
	a.mainWin = native
	w.OnClosed(func() { a.mainClosed(native) })
}

func (a *app) mainClosed(win nativeWindow) {
	if a.mainWin == win {
		a.mainWin = nil
	}
}

type settingsWindow struct {
	win nativeWindow
}

func (a *app) settingsOpen() bool {
	return a.settings != nil && a.settings.win != nil && !a.settings.win.IsDestroyed()
}

// openSettings shows the independent settings window. Calling it while the
// window exists only focuses it, and an explicit other account switches the
// account detail without closing the window. A generic open keeps the
// category the user was viewing.
func (a *app) openSettings(id string) {
	if a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	if a.settingsOpen() {
		if id != "" {
			if ac, ok := accountByID(cfg.Accounts, id); ok && a.SettingsID.Peek() != ac.ID {
				a.SettingsID.Set(ac.ID)
				a.PrefsOpen.Set(false)
				a.StorageOpen.Set(false)
				a.SyncOpen.Set(false)
			}
		}
		a.settings.win.Focus()
		return
	}
	if _, ok := accountByID(cfg.Accounts, id); !ok {
		id = ""
		if current, ok := accountByID(cfg.Accounts, a.Box.Peek().Account.ID); ok {
			id = current.ID
		}
		if id == "" && len(cfg.Accounts) > 0 {
			id = cfg.Accounts[0].ID
		}
	}
	a.SettingsID.Set(id)
	a.PrefsOpen.Set(false)
	a.StorageOpen.Set(false)
	a.SyncOpen.Set(false)
	win := a.newWindow(windowSpec{
		title: "Mailvell 设置", width: 1000, height: 760,
		minWidth: 880, minHeight: 620,
		parent: a.mainWin, content: a.views.SettingsContent(),
	})
	if win == nil || win.IsDestroyed() {
		return
	}
	sw := &settingsWindow{win: win}
	a.settings = sw
	win.OnClosed(func() {
		if a.form != nil && a.form.owner == win && !a.form.win.IsDestroyed() {
			a.form.win.Close()
		}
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

func (a *app) formOwner(settings bool) nativeWindow {
	if settings && a.settingsOpen() {
		return a.settings.win
	}
	return a.mainWin
}
