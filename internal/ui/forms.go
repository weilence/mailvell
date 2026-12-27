package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) field(label, value string) *ui.Signal[string] {
	sig := ui.NewSignal(value)
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(v.muted(), s.Width(120))
		ui.TextInput(sig).Password(label == "密码 / 授权码").Label(label).Style(grow)
	})
	return sig
}

func (v *View) form(label string, failure *ui.Signal[string], fn func()) {
	ui.Row().Style(wide, grow, s.Justify(s.Center)).Children(func() {
		ui.Column().Disabled(v.state.Locked).Style(panel, s.Width(780), s.Padding(24)).Children(func() {
			ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(v.heading(), grow)
				ui.Button("取消").Disabled(v.state.Locked).OnClick(func() {
					if v.actions.CloseForm != nil {
						v.actions.CloseForm()
					}
				})
			})
			if failure != nil {
				ui.Show(func() bool { return failure.Get() != "" }, func() {
					ui.Text(failure).Style(wide, s.TextColor(s.Palette.Danger), v.font(13)).Selectable()
				})
			}
			fn()
		})
	})
}

type serverFields struct {
	host, port, security, username, password *ui.Signal[string]
}

func (v *View) serverPanel(protocol string, ep mc.Endpoint) serverFields {
	var f serverFields
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(9), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		label := "收信"
		if protocol == "SMTP" {
			label = "发信"
		}
		ui.Text(label).Style(s.FontWeight(s.Bold))
		f.host = v.field(protocol+" 服务器", ep.Host)
		f.port = v.field(label+"端口", ep.Port)
		f.security = ui.NewSignal(ep.Security)
		ui.Select(f.security, []string{"TLS", "STARTTLS"}).Label(label + "加密").Style(wide)
		f.username = v.field(label+"登录名", ep.Username)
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

func (v *View) renderSetup(m SetupModel, failure *DialogState) {
	var failureSignal *ui.Signal[string]
	var report func(string)
	if failure != nil {
		failureSignal = failure.Error
		report = func(message string) { failure.Error.Set(message) }
	} else {
		report = func(string) {}
	}
	if m.Problem != "" {
		v.form(m.Label, failureSignal, func() { ui.Text(m.Problem).Style(v.muted()) })
		return
	}
	target := m.Target
	extra, edit := m.Extra, m.Edit
	v.form(m.Label, failureSignal, func() {
		var addr, name *ui.Signal[string]
		if extra {
			ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text("邮箱账户").Style(v.muted(), s.Width(120))
				ui.Text(m.Account.Email).Selectable().Style(grow)
			})
			addr = v.field("发件邮箱地址", target.Email)
			name = v.field("显示名称（可选）", target.Name)
		} else {
			name = v.field("显示名称", target.Name)
			addr = v.field("邮件地址", target.Email)
		}
		var in, out serverFields
		ui.Row().Style(wide, s.Gap(12)).Children(func() {
			if !extra {
				in = v.serverPanel("IMAP", target.Incoming)
			}
			out = v.serverPanel("SMTP", target.Outgoing)
		})
		note := "登录名留空时使用邮件地址。"
		if extra {
			note = "发件邮箱地址必填，可以与当前邮箱相同。发信登录名留空时使用发件邮箱地址。"
		}
		if edit && !extra {
			note += "服务器和地址不变时，密码留空沿用已保存的凭证。"
		}
		ui.Text(note).Style(v.muted())
		sent := v.field("已发送文件夹", target.SentFolder)
		auto := ui.NewSignal(target.ServerSaves)
		ui.Checkbox(auto, "服务商自动保存已发送邮件，跳过 IMAP 追加")
		ui.PrimaryButton("保存").Disabled(v.state.Locked).OnClick(func() {
			email := strings.TrimSpace(addr.Peek())
			if extra && email == "" {
				report("请填写发件邮箱地址")
				return
			}
			report("")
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
			sub := SetupSubmission{
				Label: m.Label, Account: m.Account, Target: m.Target,
				Name: item.Name, Email: item.Email, SentFolder: item.SentFolder,
				ServerSaves: item.ServerSaves, Incoming: item.Incoming, Outgoing: item.Outgoing,
				IMAPPassword: imapPassword, SMTPPassword: out.password.Peek(),
			}
			if v.actions.SaveSetup != nil {
				v.actions.SaveSetup(sub, func() {
					out.password.Set("")
					if !extra {
						in.password.Set("")
					}
				})
			}
		})
	})
}
