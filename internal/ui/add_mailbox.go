package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func setupHint(address string) string {
	email := strings.TrimSpace(address)
	if email == "" {
		return "支持网易 163、126、yeah.net、QQ 邮箱、Gmail、iCloud 和 Yahoo Mail。"
	}
	if p, ok := mc.LookupPreset(email); ok {
		return p.Hint
	}
	_, domain, ok := strings.Cut(strings.ToLower(email), "@")
	if !ok || !strings.Contains(domain, ".") {
		return "请输入完整的邮箱地址，例如 name@163.com。"
	}
	switch domain {
	case "outlook.com", "hotmail.com", "live.com", "msn.com":
		return "此邮箱需要 Microsoft OAuth 登录，Mailvell 暂不支持。请勿输入 Microsoft 账户密码。"
	}
	return "没有匹配到服务商。请检查邮箱地址，或选择手动设置。"
}

func (v *View) addMailbox(d *DialogState) {
	manual := ui.NewSignal(false)
	var addr, name *ui.Signal[string]
	ui.DynamicOn(manual.Get, func(custom bool) {
		if custom {
			m := SetupModel{}
			if v.actions.SetupModel != nil {
				m = v.actions.SetupModel("手动设置邮箱", strings.TrimSpace(addr.Peek()), name.Peek())
			}
			v.renderSetup(m, d)
			return
		}
		v.form("添加邮箱", d.Error, func() {
			ui.Text("输入邮箱地址，自动配置收信和发信。").Style(v.muted())
			ui.Column().Style(wide, s.PaddingY(12), s.Gap(14)).Children(func() {
				addr = v.field("邮件地址", "")
				secret := v.field("密码 / 授权码", "")
				name = v.field("显示名称（可选）", "")
				details := ui.NewSignal(false)
				ui.Watch(addr.Get, func(value, prev string) {
					if value != prev {
						secret.Set("")
						details.Set(false)
						if d != nil && d.Error != nil {
							d.Error.Set("")
						}
					}
				})
				ui.Column().Style(wide, s.Padding(16), s.Radius(10), s.Background(s.Palette.Background), s.Gap(10)).Children(func() {
					ui.Text(func() string {
						if p, ok := mc.LookupPreset(addr.Get()); ok {
							return "已识别 · " + p.Provider
						}
						return "快速设置"
					}).Style(s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent))
					ui.Text(func() string { return setupHint(addr.Get()) }).Style(wide)
					ui.Show(func() bool { _, ok := mc.LookupPreset(addr.Get()); return ok }, func() {
						ui.Checkbox(details, "查看服务器设置")
						ui.Show(details.Get, func() {
							ui.Text(func() string {
								p, _ := mc.LookupPreset(addr.Get())
								return "收信    " + p.Incoming.Address() + "    " + p.Incoming.Security
							}).Style(v.muted())
							ui.Text(func() string {
								p, _ := mc.LookupPreset(addr.Get())
								return "发信    " + p.Outgoing.Address() + "    " + p.Outgoing.Security
							}).Style(v.muted())
						})
					})
				})
				ui.Text("验证时以只读方式打开收件箱，不发送邮件。验证成功后将凭证保存到系统钥匙串。").Style(v.muted(), wide)
				ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Button("手动设置").OnClick(func() {
						secret.Set("")
						if d != nil && d.Error != nil {
							d.Error.Set("")
						}
						manual.Set(true)
					})
					ui.Column().Style(grow)
					ui.PrimaryButton("验证并添加").Disabled(func() bool {
						_, ok := mc.LookupPreset(addr.Get())
						return !ok || strings.TrimSpace(secret.Get()) == ""
					}).OnClick(func() {
						if v.actions.AddPreset == nil {
							return
						}
						if d != nil && d.Error != nil {
							d.Error.Set("")
						}
						v.actions.AddPreset(PresetSubmission{
							Email: addr.Peek(), Name: name.Peek(), Secret: secret.Peek(),
						}, func() { secret.Set("") })
					})
				})
			})
		})
	})
}
