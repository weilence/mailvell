package ui

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CustomTitleBar keeps the window frame and its content in sync.
const CustomTitleBar = runtime.GOOS != "darwin"

var (
	minimizeIcon = glyph("M5 12 H19")
	maximizeIcon = glyph("M5 5 H19 V19 H5 Z")
	restoreIcon  = glyph("M4 8 H16 V20 H4 Z M8 8 V4 H20 V16 H16")
	closeIcon    = glyph("M5 5 L19 19 M19 5 L5 19")
)

func (v *View) windowBar() {
	w := mygo.CurrentWindow()
	maximized := ui.NewSignal(w != nil && w.IsMaximized())
	if w != nil {
		c := ui.Current()
		update := func() { c.Post(func() { maximized.Set(w.IsMaximized()) }) }
		ui.OnCleanup(w.OnMaximize(update))
		ui.OnCleanup(w.OnUnmaximize(update))
	}
	ui.Row().Style(wide, s.Height(36), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().DragWindow().Style(grow, s.Height(s.Fill), s.PaddingLeft(14), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Image(appIconBitmap).Label("Mailvell 图标").Style(s.Width(20), s.Height(20))
			ui.Text("Mailvell").Style(v.font(16), s.FontWeight(s.Bold))
		})
		control := func(label string, icon *ui.SVG, action func()) ui.Element {
			el := ui.Button("").Label(label).Tooltip(label).Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0))
			el.Children(func() { ui.Icon(icon).Style(s.FontSize(16)) })
			el.OnClick(action)
			return el
		}
		control("最小化", minimizeIcon, func() {
			if w != nil {
				w.Minimize()
			}
		})
		ui.DynamicOn(maximized.Get, func(on bool) {
			if on {
				control("还原", restoreIcon, func() {
					if w != nil {
						w.ToggleMaximize()
					}
				})
			} else {
				control("最大化", maximizeIcon, func() {
					if w != nil {
						w.ToggleMaximize()
					}
				})
			}
		})
		control("关闭", closeIcon, func() {
			if w != nil {
				w.Close()
			}
		}).Style(s.Hover(s.Background(s.Palette.Danger), s.TextColor(s.Palette.AccentText)))
	})
}

// auxiliaryWindowBar gives the frameless settings and account-management
// windows a draggable title strip with the shared app icon, the window title
// and native-style window controls.
func (v *View) auxiliaryWindowBar(title string, closeWindow func()) {
	w := mygo.CurrentWindow()
	ui.Row().Style(wide, s.Height(36), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().DragWindow().Style(grow, s.Height(s.Fill), s.PaddingLeft(14), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Image(appIconBitmap).Label("Mailvell 图标").Style(s.Width(20), s.Height(20))
			ui.Text(title).Style(v.font(15), s.FontWeight(s.Bold))
		})
		ui.Button("").Label("最小化").Tooltip("最小化").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			if w != nil {
				w.Minimize()
			}
		}).Children(func() { ui.Icon(minimizeIcon).Style(s.FontSize(16)) })
		ui.Button("").Label("关闭窗口").Tooltip("关闭窗口").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			if closeWindow != nil {
				closeWindow()
			}
		}).Children(func() { ui.Icon(closeIcon).Style(s.FontSize(16)) })
	})
}
