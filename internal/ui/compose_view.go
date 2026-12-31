package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/ui/composer"
)

// ComposerWindow supplies the native frame and the shared application theme.
func (v *View) ComposerWindow(form *composer.Form, actions composer.Actions, minimize, requestClose func()) {
	v.windowTheme()
	ui.Column().Style(full, s.Background(mailPaper), s.TextColor(mailInk)).Children(func() {
		if CustomTitleBar {
			v.composerWindowBar(form.WindowTitle(), minimize, requestClose)
		}
		form.Render(actions, v.composeStyles())
	})
}

func (v *View) composerWindowBar(title string, minimize, requestClose func()) {
	ui.Row().Style(wide, s.Height(36), s.Background(mailSide)).Children(func() {
		ui.Row().DragWindow().Style(grow, s.Height(s.Fill), s.PaddingLeft(14), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Image(appIconBitmap).Label("Mailvell 图标").Style(s.Width(18), s.Height(18))
			ui.Text(title).Style(v.font(15), s.FontWeight(s.Bold))
		})
		ui.Button("").Label("最小化").Tooltip("最小化").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(minimize).Children(func() { ui.Icon(minimizeIcon).Style(s.FontSize(16)) })
		ui.Button("").Label("关闭").Tooltip("关闭窗口").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(requestClose).Children(func() { ui.Icon(closeIcon).Style(s.FontSize(16)) })
	})
}

func (v *View) composeStyles() composer.Styles {
	return composer.Styles{Wide: wide, Grow: grow, Flat: flat, Muted: s.Of(v.font(13), s.TextColor(mailMuted)), Small: v.font(13),
		Body: v.font(15), Attachment: clipIcon, Remove: closeIcon, Line: mailLine, FileSize: FormatCacheSize, Fill: mailSide, Accent: mailAccent}
}
