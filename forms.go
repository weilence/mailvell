package main

import (
	"context"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (a *app) field(label, value string) *ui.Signal[string] {
	v := ui.NewSignal(value)
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(a.muted(), s.Width(120))
		ui.TextInput(v).Password(label == "密码 / 授权码").Label(label).Style(grow)
	})
	return v
}

func (a *app) form(label string, fn func()) {
	ui.Row().Style(wide, grow, s.Justify(s.Center)).Children(func() {
		ui.Column().Disabled(a.locked).Style(panel, s.Width(780), s.Padding(24)).Children(func() {
			ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(a.heading(), grow)
				ui.Button("取消").Disabled(a.locked).OnClick(func() { a.cancelForm() })
			})
			fn()
		})
	})
}

type serverFields struct {
	host, port, security, username, password *ui.Signal[string]
}

func (a *app) serverPanel(protocol string, ep mc.Endpoint) serverFields {
	var f serverFields
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(9), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		label := "收信"
		if protocol == "SMTP" {
			label = "发信"
		}
		ui.Text(label).Style(s.FontWeight(s.Bold))
		f.host = a.field(protocol+" 服务器", ep.Host)
		f.port = a.field(label+"端口", ep.Port)
		f.security = ui.NewSignal(ep.Security)
		ui.Select(f.security, []string{"TLS", "STARTTLS"}).Label(label + "加密").Style(wide)
		f.username = a.field(label+"登录名", ep.Username)
		f.password = ui.NewSignal("")
		ui.TextInput(f.password).Password(true).Placeholder(label + "密码 / 授权码").Label(label + "密码").Style(wide)
	})
	return f
}
func (f serverFields) endpoint(email string) mc.Endpoint {
	username := strings.TrimSpace(f.username.Peek())
	if username == "" {
		username = email
	}
	return mc.Endpoint{Host: strings.TrimSpace(f.host.Peek()), Port: strings.TrimSpace(f.port.Peek()), Username: username, Security: f.security.Peek()}
}
func (a *app) setup(label, initialEmail, initialName string) {
	extra := strings.HasSuffix(label, "发件身份")
	edit := strings.HasPrefix(label, "编辑")
	cfg := *a.config.Peek()
	target := mc.Account{Name: initialName, Email: initialEmail, Incoming: mc.Endpoint{Port: "993", Security: "TLS"}, Outgoing: mc.Endpoint{Port: "465", Security: "TLS"}}
	var ac mc.Account
	if extra || edit {
		var ok bool
		ac, ok = a.settingsAccount()
		if !ok {
			a.form(label, func() { ui.Text("尚未添加邮箱账户").Style(a.muted()) })
			return
		}
	}
	if extra {
		if edit {
			found := false
			for _, i := range cfg.Identities {
				if i.AccountID == ac.ID && i.ID == a.editID {
					target.ID, target.Email, target.Name = i.ID, i.Email, i.Name
					target.Outgoing, target.SentFolder, target.ServerSaves = i.Outgoing, i.SentFolder, i.ServerSaves
					found = true
				}
			}
			if !found {
				a.form(label, func() { ui.Text("未找到要编辑的发件身份").Style(a.muted()) })
				return
			}
		}
	} else if edit {
		target = ac
	} else if p, ok := mc.LookupPreset(initialEmail); ok {
		target.Incoming, target.Outgoing, target.ServerSaves = p.Incoming, p.Outgoing, p.ServerSaves
		if target.Incoming.Username == p.Outgoing.Username {
			target.Incoming.Username = ""
		}
		target.Outgoing.Username = ""
	}
	a.form(label, func() {
		var addr, name *ui.Signal[string]
		if extra {
			ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text("邮箱账户").Style(a.muted(), s.Width(120))
				ui.Text(ac.Email).Selectable().Style(grow)
			})
			addr = a.field("发件邮箱地址", target.Email)
			name = a.field("显示名称（可选）", target.Name)
		} else {
			name = a.field("显示名称", target.Name)
			addr = a.field("邮件地址", target.Email)
		}
		var in, out serverFields
		ui.Row().Style(wide, s.Gap(12)).Children(func() {
			if !extra {
				in = a.serverPanel("IMAP", target.Incoming)
			}
			out = a.serverPanel("SMTP", target.Outgoing)
		})
		note := "登录名留空时使用邮件地址。"
		if extra {
			note = "发件邮箱地址必填，可以与当前邮箱相同。发信登录名留空时使用发件邮箱地址。"
		}
		if edit && !extra {
			note += "服务器和地址不变时，密码留空沿用已保存的凭证。"
		}
		ui.Text(note).Style(a.muted())
		sent := a.field("已发送文件夹", target.SentFolder)
		auto := ui.NewSignal(target.ServerSaves)
		ui.Checkbox(auto, "服务商自动保存已发送邮件，跳过 IMAP 追加")
		ui.PrimaryButton("保存").Disabled(a.locked).OnClick(func() {
			email := strings.TrimSpace(addr.Peek())
			if extra && email == "" {
				a.status.Set("请填写发件邮箱地址")
				return
			}
			item := target
			item.Name = strings.TrimSpace(name.Peek())
			item.Email = email
			item.Outgoing = out.endpoint(email)
			item.SentFolder = strings.TrimSpace(sent.Peek())
			item.ServerSaves = auto.Peek()
			var imapPassword string
			if !extra {
				item.Incoming = in.endpoint(email)
				imapPassword = in.password.Peek()
			}
			smtpPassword := out.password.Peek()
			a.run("保存", true, func(ctx context.Context) (func(), error) {
				var next mc.Config
				var err error
				if extra {
					next, err = a.store.PutIdentity(cfg, mc.Identity{ID: item.ID, AccountID: ac.ID, Name: item.Name, Email: item.Email, Outgoing: item.Outgoing, SentFolder: item.SentFolder, ServerSaves: item.ServerSaves}, smtpPassword)
				} else {
					next, err = a.store.PutAccount(cfg, item, imapPassword, smtpPassword)
				}
				var warning *mc.CleanupError
				if errors.As(err, &warning) {
					err = nil
				}
				return func() {
					out.password.Set("")
					if !extra {
						in.password.Set("")
					}
					a.updateConfig(next)
					if extra {
						// The identity form always returns to the account it belongs to.
						a.settingsID.Set(ac.ID)
						a.back = ""
						a.mode.Set("设置")
						if warning != nil {
							a.status.Set(warning.Error())
						}
						return
					}
					if edit {
						clear(a.cache)
						delete(a.directories, item.ID)
						a.editID = ""
						a.settingsID.Set(item.ID)
						a.enterMode("设置", "")
						if a.box.Peek().Account.ID == item.ID {
							a.open(item, "INBOX")
						}
						if warning != nil {
							a.status.Set(warning.Error())
						}
						return
					}
					a.back = ""
					a.mode.Set("")
					a.open(next.Accounts[len(next.Accounts)-1], "INBOX")
					if warning != nil {
						a.status.Set(warning.Error())
					}
				}, err
			})
		})
	})
}
