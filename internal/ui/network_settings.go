package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) networkSettings() {
	current := v.state.Config.Peek().EffectiveImageProxy()
	if current.Validate() != nil {
		current.Mode = mc.ImageProxyManual
	}
	mode, address, note := ui.NewSignal(current.Mode), ui.NewSignal(current.URL), ui.NewSignal("")
	ui.Text("网络与代理").Style(v.heading())
	ui.Text("目前此设置仅用于已授权的邮件远程图片，不影响邮件收发和同步。").Style(v.muted(), wide)
	ui.Divider()
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Text("代理模式").Style(v.muted(), s.Width(96))
		ui.SelectNamed(mode, []string{mc.ImageProxySystem, mc.ImageProxyManual}, func(value string) string {
			switch value {
			case mc.ImageProxyManual:
				return "手动配置代理"
			default:
				return "使用系统代理"
			}
		}).Label("代理模式").Style(grow).Disabled(v.state.Locked)
	})
	ui.Show(func() bool { return mode.Get() == mc.ImageProxyManual }, func() {
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text("代理地址").Style(v.muted(), s.Width(96))
			ui.TextInput(address).Label("代理地址").Placeholder("http://127.0.0.1:7897").Style(grow).Disabled(v.state.Locked)
		})
		ui.Text("仅支持 HTTP 代理，请填写 IP 和端口，例如 http://127.0.0.1:7897。").Style(v.muted(), wide)
	})
	ui.Show(func() bool { return mode.Get() == mc.ImageProxySystem }, func() {
		ui.Text("使用系统 HTTP 代理设置。自动配置脚本不受支持。").Style(v.muted(), wide)
	})
	ui.Text("设置仅适用于授权后的 HTTP(S) 图片，包括样式中的背景图片。").Style(v.muted(), wide)
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.PrimaryButton("保存代理设置").Disabled(v.state.Locked).OnClick(func() {
			p := mc.ImageProxySettings{Mode: mode.Peek(), URL: address.Peek()}
			if err := p.Validate(); err != nil {
				note.Set(err.Error())
				return
			}
			if v.actions.SaveImageProxy != nil {
				note.Set("正在保存…")
				v.actions.SaveImageProxy(p, note)
			}
		})
		ui.Text(note).Style(v.muted(), grow)
	})
}
