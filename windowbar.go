package main

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	minimizeIcon = glyph("M5 12 H19")
	maximizeIcon = glyph("M5 5 H19 V19 H5 Z")
	restoreIcon  = glyph("M4 8 H16 V20 H4 Z M8 8 V4 H20 V16 H16")
	closeIcon    = glyph("M5 5 L19 19 M19 5 L5 19")
	mailIcon     = glyph("M3 5 H21 V19 H3 Z M3 6 L12 13 21 6")
)

func (a *app) windowBar() {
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
			ui.Icon(mailIcon).Style(s.FontSize(20), s.TextColor(s.Palette.Accent))
			ui.Text("Mailvell").Style(a.font(16), s.FontWeight(s.Bold))
		})
		control := func(label string, icon *ui.SVG, action func()) ui.Element {
			el := ui.Button("").Label(label).Tooltip(label).Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0))
			el.Children(func() { ui.Icon(icon).Style(s.FontSize(16)) })
			if w != nil {
				el.OnClick(action)
			}
			return el
		}
		control("最小化", minimizeIcon, w.Minimize)
		ui.DynamicOn(maximized.Get, func(on bool) {
			if on {
				control("还原", restoreIcon, w.ToggleMaximize)
			} else {
				control("最大化", maximizeIcon, w.ToggleMaximize)
			}
		})
		control("关闭", closeIcon, w.Close).Style(s.Hover(s.Background(s.Palette.Danger), s.TextColor(s.Palette.AccentText)))
	})
}
