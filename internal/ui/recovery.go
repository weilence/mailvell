package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

const RecoveryID = "\x00recover"

type Recovery struct {
	File     bool
	Transfer *mc.Transfer
	Items    []account.Account
	Message  string
}

func (v *View) recoveryPanel() {
	ui.OnCleanup(func() { v.state.Recovery.Set(nil) })
	password := ui.NewSignal("")
	confirm := ui.NewSignal("")
	ui.Column().Style(wide, grow, s.Gap(12)).Children(func() {
		ui.Dynamic(func() {
			page := v.state.Recovery.Get()
			if page == nil {
				return
			}
			if page.File {
				ui.Text("加密配置迁移").Style(v.heading())
				ui.Text("仅迁移密码登录的邮箱及其独立发件身份，包含密码和授权码。OAuth 邮箱请在新设备重新授权。导入后系统可能同步邮箱凭证。").Style(wide, v.muted())
				if page.Transfer == nil {
					ui.TextInput(password).Password(true).Label("迁移密码").Placeholder("迁移密码，导出时至少 12 个字符").Style(wide)
					ui.TextInput(confirm).Password(true).Label("确认迁移密码").Placeholder("仅导出时再次输入密码").Style(wide)
					ui.Row().Style(wide, s.Gap(8)).Children(func() {
						ui.Button("选择文件并解密").Disabled(v.state.Locked).OnClick(func() {
							v.actions.TransferAccounts(false, password.Peek(), confirm.Peek())
							password.Set("")
							confirm.Set("")
						})
						ui.Button("导出加密配置").Disabled(v.state.Locked).OnClick(func() {
							v.actions.TransferAccounts(true, password.Peek(), confirm.Peek())
							password.Set("")
							confirm.Set("")
						})
					})
				}
			} else {
				ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
					ui.Text("从已保存的邮箱添加").Style(grow, v.heading())
					ui.Button("重新查找").Disabled(v.state.Locked).OnClick(v.actions.DiscoverAccounts)
				})
				ui.Text("仅显示本机还未添加的邮箱。请核对收发服务器，确认后才会连接。").Style(wide, v.muted())
			}
			if page.Message != "" {
				ui.Text(page.Message).Style(wide, s.MaxLines(5))
			}
			if len(page.Items) == 0 {
				return
			}
			choices := make([]*ui.Signal[bool], len(page.Items))
			for i := range choices {
				choices[i] = ui.NewSignal(false)
			}
			ui.ScrollView().Style(wide, grow).Children(func() {
				ui.Column().Style(wide, s.Gap(10)).Children(func() {
					for i, a := range page.Items {
						ui.Checkbox(choices[i], a.Email).Disabled(v.state.Locked)
						ui.Text("IMAP  "+a.Incoming.Address()+" · "+a.Incoming.Security+" · "+a.Incoming.Username).Style(wide, v.muted())
						ui.Text("SMTP  "+a.Outgoing.Address()+" · "+a.Outgoing.Security+" · "+a.Outgoing.Username).Style(wide, v.muted())
						if !page.File && v.state.NewAccountEditor == nil {
							ui.Button("手动设置 " + a.Email).Style(flat).Disabled(v.state.Locked).OnClick(func() {
								if v.state.NewAccountEditor != nil {
									return
								}
								v.state.StartNewAccount()
								ed := v.state.NewAccountEditor
								ed.reset(a)
								ed.Manual.Set(true)
							})
						}
						ui.Divider()
					}
				})
			})
			ui.PrimaryButton("添加所选邮箱").Disabled(func() bool {
				if v.state.Locked.Get() {
					return true
				}
				for _, x := range choices {
					if x.Get() {
						return false
					}
				}
				return true
			}).OnClick(func() {
				var selected []account.Account
				for i, x := range choices {
					if x.Peek() {
						selected = append(selected, page.Items[i])
					}
				}
				v.actions.RestoreAccounts(page, selected)
			})
		})
	})
}
