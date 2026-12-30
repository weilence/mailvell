package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) privacySettings() {
	ui.Text("邮件隐私").Style(v.heading())
	ui.Text("邮件中的脚本永远禁用。内嵌图片可以本地显示，远程图片默认阻止；以下例外会在打开对应来信时自动加载图片。").Style(v.muted(), wide)
	ui.Text("例外只按邮件声明的发件地址匹配，无法证明发件人身份。远程图片可能记录你的 IP 地址及阅读行为。").Style(v.muted(), wide)
	ui.Divider()

	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Dynamic(func() {
			cfg := v.state.Config.Get()
			if v.actions.SetCLI != nil {
				v.cliSettings(*cfg)
				ui.Divider()
			}
			ui.Text("允许远程图片的发件人").Style(s.FontWeight(s.Bold))
			if len(cfg.ImageSenders) == 0 {
				ui.Text("尚未添加例外。可在 HTML 邮件中选择始终允许此发件人。").Style(v.muted(), wide)
			}
			for _, rule := range cfg.ImageSenders {
				label := rule.AccountID
				for _, ac := range cfg.Accounts {
					if ac.ID == rule.AccountID {
						label = ac.Email
						break
					}
				}
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Column().Style(grow, s.Gap(3)).Children(func() {
						ui.Text(rule.Address).Style(wide)
						ui.Text(fmt.Sprintf("邮箱：%s", label)).Style(v.muted(), wide)
					})
					ui.Button("移除").Label("移除 " + rule.Address).Style(flat).Disabled(v.state.Locked).OnClick(func() {
						if v.actions.SetImageSender != nil {
							v.actions.SetImageSender(rule.AccountID, rule.Address, false)
						}
					})
				})
				ui.Divider()
			}
		})
	})
}

func (v *View) cliSettings(cfg mc.Config) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text("命令行访问").Style(grow, s.FontWeight(s.Bold))
		label := "启用命令行访问"
		if cfg.CLIEnabled {
			label = "停用命令行访问"
		}
		ui.Button(label).Disabled(v.state.Locked).OnClick(func() { v.actions.SetCLI(nil, !cfg.CLIEnabled) })
	})
	ui.Text("本机命令行程序共用以下查询权限。外部 AI 可能把邮件内容发送给模型服务。停用后保留账户选择。").Style(v.muted(), wide)
	if v.actions.PlainStorage {
		ui.Text("明文模式下，能读取本地文件的程序可直接获取邮件和登录凭证。").Style(s.TextColor(s.Palette.Danger), wide)
	}
	if !cfg.CLIEnabled {
		return
	}
	for _, a := range cfg.Accounts {
		grant := mc.GrantFor(a)
		allow := !cfg.AllowsQuery(a)
		label := "允许查询"
		if !allow {
			label = "撤销查询"
		}
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(a.Email).Style(grow, s.MaxLines(1))
			ui.Button(label).Label(label + " " + a.Email).Disabled(v.state.Locked).OnClick(func() { v.actions.SetCLI(&grant, allow) })
		})
	}
}
