package ui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) privacySettings() {
	ui.Text("邮件隐私").Style(v.heading())
	ui.Text("邮件脚本始终禁用。内嵌图片可本地显示，远程图片按邮箱分别设置。").Style(v.muted(), wide)
	ui.Text("自动加载会立即应用到已打开的邮件。即使是普通图片，也可能暴露 IP 地址和阅读时间。").Style(v.muted(), wide)
	ui.Divider()

	// Keep each account's pending choice when saving another account refreshes Config.
	type draft struct {
		mode, note    *ui.Signal[string]
		styles, fonts *ui.Signal[bool]
	}
	drafts := make(map[string]draft)
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Dynamic(func() {
			cfg := v.state.Config.Get()
			ui.Text("远程图片").Style(s.FontWeight(s.Bold))
			if len(cfg.Accounts) == 0 {
				ui.Text("添加邮箱后可设置远程图片模式。").Style(v.muted(), wide)
			}
			for _, ac := range cfg.Accounts {
				current := cfg.ImageMode(ac.ID)
				ext := cfg.External[ac.ID]
				d, ok := drafts[ac.ID]
				if !ok {
					d = draft{ui.NewSignal(current), ui.NewSignal(""), ui.NewSignal(ext.Styles), ui.NewSignal(ext.Fonts)}
					drafts[ac.ID] = d
				}
				mode, note := d.mode, d.note
				saved := func() bool {
					return mode.Get() == current && d.styles.Get() == ext.Styles && d.fonts.Get() == ext.Fonts
				}
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(ac.Email).Style(grow, s.MaxLines(1)).Tooltip(ac.Email)
					ui.SelectNamed(mode, []string{mc.ImageStrict, mc.ImageSmart, mc.ImageAll}, imageModeName).Label("远程图片模式 " + ac.Email).Style(s.Width(150)).Disabled(v.state.Locked)
					ui.Button("保存").Label("保存远程图片模式 " + ac.Email).Disabled(func() bool {
						return v.state.Locked.Get() || saved()
					}).OnClick(func() {
						if v.actions.SaveImageMode != nil {
							note.Set("正在保存…")
							v.actions.SaveImageMode(ac.ID, mode.Peek(), mc.ExternalResources{Styles: d.styles.Peek(), Fonts: d.fonts.Peek()}, note)
						}
					})
				})
				ui.Text(func() string {
					switch mode.Get() {
					case mc.ImageSmart:
						return "自动加载普通图片，拦截疑似跟踪器。"
					case mc.ImageAll:
						return "自动加载所有远程图片，包括疑似跟踪器。发件人可能获知你已阅读邮件。"
					default:
						return "仅加载已授权邮件或发件人的图片，仍拦截疑似跟踪器。"
					}
				}).Style(v.muted(), wide)
				ui.Row().Style(wide, s.Gap(12)).Children(func() {
					ui.Checkbox(d.styles, "允许外部样式表").Label("允许外部样式表 " + ac.Email).Disabled(v.state.Locked)
					ui.Checkbox(d.fonts, "允许远程字体").Label("允许远程字体 " + ac.Email).Disabled(v.state.Locked)
				})
				ui.Text("这两项独立于图片模式。启用后，即使在严格保护下也可能暴露 IP 和阅读时间。").Style(v.muted(), wide)
				ui.Show(func() bool { return note.Get() != "" && (note.Get() != "已保存" || saved()) }, func() { ui.Text(note).Style(v.muted(), wide) })
			}
			ui.Divider()
			ui.Text("允许跟踪图片的来源").Style(s.FontWeight(s.Bold))
			ui.Text("仅在允许加载图片时生效，按邮箱、发件地址和图片域名精确匹配。发件地址可能被冒用。").Style(v.muted(), wide)
			if len(cfg.TrackerSources) == 0 {
				ui.Text("尚未添加例外。可在拦截详情中选择「始终允许此来源」。").Style(v.muted(), wide)
			}
			for _, rule := range cfg.TrackerSources {
				label := rule.AccountID
				if ac, ok := cfg.AccountByID(rule.AccountID); ok {
					label = ac.Email
				}
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Column().Style(grow, s.Gap(3)).Children(func() {
						ui.Text(rule.Sender + " → " + rule.Host).Style(wide)
						ui.Text("邮箱："+label).Style(v.muted(), wide)
					})
					ui.Button("移除").Label("移除跟踪来源 " + label + " " + rule.Sender + " " + rule.Host).Style(flat).Disabled(v.state.Locked).OnClick(func() {
						if v.actions.SetTrackerSource != nil {
							v.actions.SetTrackerSource(rule, false)
						}
					})
				})
			}
			ui.Divider()
			if v.actions.SetCLI != nil {
				v.cliSettings(*cfg)
				ui.Divider()
			}
			ui.Text("允许远程图片的发件人").Style(s.FontWeight(s.Bold))
			ui.Text("严格保护下自动加载以下发件人的图片。发件地址可能被冒用。").Style(v.muted(), wide)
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

func imageModeName(mode string) string {
	switch mode {
	case mc.ImageSmart:
		return "智能加载"
	case mc.ImageAll:
		return "全部加载"
	default:
		return "严格保护"
	}
}
