package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func field(label, value string) *ui.Signal[string] {
	v := ui.NewSignal(value)
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(muted, s.Width(120))
		ui.TextInput(v).Password(label == "密码 / 授权码").Label(label).Style(grow)
	})
	return v
}

func (a *app) form(label string, fn func()) {
	ui.Row().Style(wide, grow, s.Justify(s.Center)).Children(func() {
		ui.Column().Disabled(a.locked).Style(panel, s.Width(780), s.Padding(24)).Children(func() {
			ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
				ui.Text(label).Style(heading, grow)
				ui.Button("取消").Disabled(a.locked).OnClick(func() { a.switchMode("") })
			})
			fn()
		})
	})
}

type serverFields struct {
	host, port, security, username, password *ui.Signal[string]
}

func serverPanel(protocol string, ep mc.Endpoint) serverFields {
	var f serverFields
	ui.Column().Style(grow, s.Width(0), s.Padding(14), s.Gap(9), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		label := "收信"
		if protocol == "SMTP" {
			label = "发信"
		}
		ui.Text(label).Style(s.FontWeight(s.Bold))
		f.host = field(protocol+" 服务器", ep.Host)
		f.port = field(label+"端口", ep.Port)
		f.security = ui.NewSignal(ep.Security)
		ui.Select(f.security, []string{"TLS", "STARTTLS"}).Label(label + "加密").Style(wide)
		f.username = field(label+"登录名", ep.Username)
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
	ac := a.box.Peek().Account
	cfg := *a.config.Peek()
	target := mc.Account{Name: initialName, Email: initialEmail, Incoming: mc.Endpoint{Port: "993", Security: "TLS"}, Outgoing: mc.Endpoint{Port: "465", Security: "TLS"}}
	if extra {
		if edit {
			for _, i := range cfg.Identities {
				if i.AccountID == ac.ID && i.ID == a.editID {
					target.ID, target.Email, target.Name = i.ID, i.Email, i.Name
					target.Outgoing, target.SentFolder, target.ServerSaves = i.Outgoing, i.SentFolder, i.ServerSaves
				}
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
				ui.Text("邮箱账户").Style(muted, s.Width(120))
				ui.Text(ac.Email).Selectable().Style(grow)
			})
			addr = field("发件邮箱地址", target.Email)
			name = field("显示名称（可选）", target.Name)
		} else {
			name = field("显示名称", target.Name)
			addr = field("邮件地址", target.Email)
		}
		var in, out serverFields
		ui.Row().Style(wide, s.Gap(12)).Children(func() {
			if !extra {
				in = serverPanel("IMAP", target.Incoming)
			}
			out = serverPanel("SMTP", target.Outgoing)
		})
		note := "登录名留空时使用邮件地址。"
		if extra {
			note = "发件邮箱地址必填，可以与当前邮箱相同。发信登录名留空时使用发件邮箱地址。"
		}
		if edit && !extra {
			note += "服务器和地址不变时，密码留空沿用已保存的凭证。"
		}
		ui.Text(note).Style(muted)
		sent := field("已发送文件夹", target.SentFolder)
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
					a.config.Set(&next)
					a.mode.Set("")
					if !extra {
						selected := next.Accounts[len(next.Accounts)-1]
						if edit {
							clear(a.cache)
							delete(a.directories, item.ID)
							for _, v := range next.Accounts {
								if v.ID == item.ID {
									selected = v
								}
							}
						}
						a.open(selected, "INBOX")
					}
					if warning != nil {
						a.status.Set(warning.Error())
					}
				}, err
			})
		})
	})
}

func reply(s mc.Summary, body, mode string, c mc.Config) mc.Draft {
	d := mc.Draft{Subject: s.Subject, Body: "\n\n" + s.Date.Local().Format("2006-01-02 15:04") + "  " + s.From + " 写道：\n> " + strings.ReplaceAll(body, "\n", "\n> ")}
	if mode == "转发" {
		d.Subject = "Fwd: " + s.Subject
		return d
	}
	d.InReplyTo = s.MessageID
	d.To = s.ReplyTo
	if d.To == "" {
		d.To = s.From
	}
	if !strings.HasPrefix(strings.ToLower(d.Subject), "re:") {
		d.Subject = "Re: " + d.Subject
	}
	if mode == "全部回复" {
		skip := map[string]bool{}
		for _, a := range c.Accounts {
			skip[strings.ToLower(a.Email)] = true
		}
		for _, i := range c.Identities {
			skip[strings.ToLower(i.Email)] = true
		}
		var cc []string
		for j, line := range []string{d.To, s.To, s.Cc} {
			list, _ := mail.ParseAddressList(line)
			for _, addr := range list {
				k := strings.ToLower(addr.Address)
				if j > 0 && !skip[k] {
					cc = append(cc, addr.String())
				}
				skip[k] = true
			}
		}
		d.Cc = strings.Join(cc, ", ")
	}
	return d
}

func readFile(path string) (mc.Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return mc.Attachment{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (18<<20)+1))
	if len(data) > 18<<20 {
		return mc.Attachment{}, fmt.Errorf("附件超过 18 MiB")
	}
	return mc.Attachment{Name: filepath.Base(path), Data: data}, err
}

func senderChoices(cfg mc.Config, ac mc.Account, replyTo *mc.Summary) ([]mc.Identity, int) {
	senders := cfg.Senders(ac)
	if replyTo != nil {
		for _, line := range []string{replyTo.To, replyTo.Cc} {
			list, _ := mail.ParseAddressList(line)
			for _, addr := range list {
				for j, i := range senders {
					if strings.EqualFold(i.Email, addr.Address) {
						return senders, j
					}
				}
			}
		}
	}
	return senders, 0
}

func (a *app) compose(mode string) {
	cfg := *a.config.Peek()
	ac := a.box.Peek().Account
	var replying *mc.Summary
	if mode == "回复" || mode == "全部回复" {
		replying = &a.message.Peek().Summary
	}
	senders, selected := senderChoices(cfg, ac, replying)
	ids := map[string]mc.Identity{}
	var choices []string
	for j, i := range senders {
		label := "独立身份"
		if j == 0 {
			label = "账户默认"
		}
		v := fmt.Sprintf("%s   %s <%s>   ·   %s", label, i.Name, i.Email, i.Outgoing.Host)
		if _, used := ids[v]; used {
			v = fmt.Sprintf("%s   (%d)", v, j+1)
		}
		ids[v] = i
		choices = append(choices, v)
	}
	from := ui.NewSignal(choices[selected])
	var initial mc.Draft
	var files []mc.Attachment
	if mode != "写邮件" {
		m := a.message.Peek()
		initial = reply(m.Summary, m.Body, mode, cfg)
		if mode == "转发" {
			files = m.Attachments
		}
	}
	attachments := ui.NewSignal(&files)
	a.form(mode, func() {
		ui.SelectNamed(from, choices, func(v string) string {
			if v == "" {
				return "请选择发件身份"
			}
			return v
		}).Label("发件身份").Style(wide)
		to := field("收件人", initial.To)
		cc := field("抄送", initial.Cc)
		bcc := field("密送", "")
		subject := field("主题", initial.Subject)
		body := ui.NewSignal(initial.Body)
		ui.TextArea(body).Label("正文").Style(wide, grow)
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Button("添加附件").Disabled(a.locked).OnClick(func() {
				prev := *attachments.Peek()
				a.run("添加附件", true, func(ctx context.Context) (func(), error) {
					paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: true})
					if err != nil {
						return nil, err
					}
					next := append([]mc.Attachment(nil), prev...)
					size := 0
					for _, f := range prev {
						size += len(f.Data)
					}
					for _, p := range paths {
						f, e := readFile(p)
						if e != nil {
							return nil, e
						}
						size += len(f.Data)
						if size > 18<<20 {
							return nil, fmt.Errorf("附件总计超过 18 MiB")
						}
						next = append(next, f)
					}
					return func() { attachments.Set(&next) }, nil
				})
			})
			ui.Text(func() string {
				var names []string
				for _, f := range *attachments.Get() {
					names = append(names, f.Name)
				}
				return strings.Join(names, ", ")
			}).Style(muted, grow, s.MaxLines(2))
			ui.Button("清空附件").Disabled(a.locked).OnClick(func() { attachments.Set(&[]mc.Attachment{}) })
			ui.PrimaryButton("发送").Disabled(func() bool { return a.locked.Get() || from.Get() == "" }).OnClick(func() {
				i := ids[from.Peek()]

				d := mc.Draft{To: to.Peek(), Cc: cc.Peek(), Bcc: bcc.Peek(), Subject: subject.Peek(), Body: body.Peek(), InReplyTo: initial.InReplyTo, Attachments: *attachments.Peek()}
				a.run("发送", true, func(ctx context.Context) (func(), error) {
					result, err := a.client.Deliver(ctx, ac, i, d)
					if !result.Accepted {
						return nil, err
					}
					var id string
					if len(result.Raw) > 0 {
						if a.disk != nil {
							id, _ = a.disk.QueueSent(context.WithoutCancel(ctx), ac, i, result.Raw)
						}
						err = a.client.ArchiveSent(ctx, ac, i, result.Raw)
						if err == nil && id != "" {
							err = a.disk.FinishSent(context.WithoutCancel(ctx), id)
						}
					}
					return func() {
						a.mode.Set("")
						a.status.Set("SMTP 已接受邮件")
						if err != nil {
							job := &copyJob{id: id, account: ac, identity: i, next: a.pending.Peek()}
							note := "SMTP 已接受，归档待确认，请勿重发"
							if id == "" {
								job.raw = result.Raw
								note += "，重试副本仅本次有效"
							}
							a.pending.Set(job)
							a.status.Set(note + " · " + err.Error())
						}
					}, nil
				})
			})
		})
	})
}

func (a *app) settings() {
	ac := a.box.Peek().Account
	a.form("账户设置", func() {
		if ac.ID == "" {
			ui.Text("请先添加邮箱")
			return
		}
		ui.Text(accountName(ac) + "   ·   " + ac.Email).Style(heading)
		ui.Text("收信 IMAP    " + ac.Incoming.Address()).Style(muted)
		ui.Text("默认发信 SMTP    " + ac.Outgoing.Address()).Style(muted)
		ui.Button("编辑邮箱").OnClick(func() { a.editID = ac.ID; a.switchMode("编辑邮箱") })
		ui.Text("独立发件身份").Style(heading)
		ui.ScrollView().Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(10)).Children(func() {
				for _, i := range a.config.Peek().Identities {
					if i.AccountID != ac.ID {
						continue
					}
					ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
						ui.Text(i.Email + "    ·    " + i.Outgoing.Address()).Style(grow)
						ui.Button("编辑发件身份").OnClick(func() { a.editID = i.ID; a.switchMode("编辑发件身份") })
					})
				}
			})
		})
		ui.Button("添加发件身份").OnClick(func() { a.switchMode("添加发件身份") })
	})
}
