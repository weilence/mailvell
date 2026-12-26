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

func (a *app) setup(label, initialEmail, initialName string) {
	smtp := strings.HasSuffix(label, "发件身份")
	edit := ""
	if strings.HasPrefix(label, "编辑") {
		edit = a.editID
	}
	ac := a.box.Peek().Account
	cfg := *a.config.Peek()
	a.form(label, func() {
		port, email, protocol := "993", initialEmail, "IMAP"
		if smtp {
			port, email, protocol = "465", ac.Email, "SMTP"
			ui.Text("关联邮箱 · " + email + "     此身份只发信，不重复收信。").Style(muted)
		}
		endpoint := mc.Endpoint{Port: port, Security: "TLS"}
		display, sentName, serverSaves := initialName, "", false
		if !smtp && edit == "" {
			if p, ok := mc.LookupPreset(email); ok {
				endpoint = p.Incoming
				if endpoint.Username == p.Outgoing.Username {
					endpoint.Username = ""
				}
			}
		}
		if edit != "" {
			if smtp {
				for _, i := range cfg.Identities {
					if i.ID == edit {
						display, email, endpoint, sentName, serverSaves = i.Name, i.Email, i.Outgoing, i.SentFolder, i.ServerSaves
					}
				}
			} else {
				display, email, endpoint = ac.Name, ac.Email, ac.Incoming
			}
		}
		name := field("显示名称", display)
		addr := field("邮件地址", email)
		host := field(protocol+" 服务器", endpoint.Host)
		number := field("端口", endpoint.Port)
		security := ui.NewSignal(endpoint.Security)
		ui.Select(security, []string{"TLS", "STARTTLS"}).Label("连接加密").Style(wide)
		login := field("登录名（可空）", endpoint.Username)
		secret := field("密码 / 授权码", "")
		ui.Text("登录名留空时使用邮件地址。凭证保存在系统钥匙串。").Style(muted)
		sent := ui.NewSignal("")
		auto := ui.NewSignal(serverSaves)
		if smtp {
			sent = field("已发送文件夹", sentName)
			ui.Text("留空自动识别，或输入关联邮箱内的完整文件夹名。").Style(muted)
			ui.Checkbox(auto, "服务商自动保存已发送邮件，跳过 IMAP 追加")
		}
		ui.PrimaryButton("保存").Disabled(a.locked).OnClick(func() {
			email := strings.TrimSpace(addr.Peek())
			username := strings.TrimSpace(login.Peek())
			if username == "" {
				username = email
			}
			ep := mc.Endpoint{Host: strings.TrimSpace(host.Peek()), Port: number.Peek(), Username: username, Security: security.Peek()}
			password, n, folder, server := secret.Peek(), name.Peek(), sent.Peek(), auto.Peek()
			a.run("保存", true, func(ctx context.Context) (func(), error) {
				var next mc.Config
				var err error
				if smtp {
					next, err = a.store.PutIdentity(cfg, mc.Identity{ID: edit, AccountID: ac.ID, Email: email, Name: n, Outgoing: ep, SentFolder: folder, ServerSaves: server}, password)
				} else {
					next, err = a.store.PutAccount(cfg, mc.Account{ID: edit, Email: email, Name: n, Incoming: ep}, password)
				}
				var warning *mc.CleanupError
				if errors.As(err, &warning) {
					err = nil
				}
				return func() {
					secret.Set("")
					a.config.Set(&next)
					a.mode.Set("")
					if !smtp {
						target := next.Accounts[len(next.Accounts)-1]
						if edit != "" {
							clear(a.cache)
							for _, v := range next.Accounts {
								if v.ID == edit {
									target = v
								}
							}
						}
						a.open(target, "INBOX")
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

func (a *app) compose(mode string) {
	cfg := *a.config.Peek()
	accounts := map[string]mc.Account{}
	for _, ac := range cfg.Accounts {
		accounts[ac.ID] = ac
	}
	ids := map[string]mc.Identity{}
	var choices []string
	selected := ""
	for j, i := range cfg.Identities {
		v := fmt.Sprintf("%d   %s <%s>   ·   %s   →   %s", j+1, i.Name, i.Email, i.Outgoing.Host, accounts[i.AccountID].Email)
		ids[v] = i
		choices = append(choices, v)
		if selected == "" && i.AccountID == a.box.Peek().Account.ID {
			selected = v
		}
	}
	if mode != "写邮件" {
		s := a.message.Peek().Summary
		for _, line := range []string{s.Cc, s.To} {
			list, _ := mail.ParseAddressList(line)
			for _, addr := range list {
				for _, v := range choices {
					i := ids[v]
					if i.AccountID == a.box.Peek().Account.ID && strings.EqualFold(i.Email, addr.Address) {
						selected = v
					}
				}
			}
		}
	}
	from := ui.NewSignal(selected)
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
				ac := accounts[i.AccountID]
				d := mc.Draft{To: to.Peek(), Cc: cc.Peek(), Bcc: bcc.Peek(), Subject: subject.Peek(), Body: body.Peek(), InReplyTo: initial.InReplyTo, Attachments: *attachments.Peek()}
				a.run("发送", true, func(ctx context.Context) (func(), error) {
					result, err := a.client.Send(ctx, ac, i, d)
					if !result.Accepted {
						return nil, err
					}
					return func() {
						a.mode.Set("")
						a.status.Set("SMTP 已接受邮件")
						if err != nil {
							a.pending.Set(&copyJob{account: ac, identity: i, raw: result.Raw, next: a.pending.Peek()})
							a.status.Set("SMTP 已接受，归档失败，请勿重发 · " + err.Error())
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
		ui.Text(ac.Name + "   ·   " + ac.Email).Style(heading)
		ui.Text("IMAP    " + ac.Incoming.Address()).Style(muted)
		ui.Button("编辑邮箱").OnClick(func() { a.editID = ac.ID; a.switchMode("编辑邮箱") })
		ui.Text("关联的发件身份").Style(heading)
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
