package main

import (
	"context"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

var (
	wide    = s.Width(s.Fill)
	grow    = s.Of(s.Grow(1), s.MinHeight(0), s.MinWidth(0))
	full    = s.Of(wide, s.Height(s.Fill))
	muted   = s.Of(s.TextColor(s.Palette.TextMuted), s.FontSize(13))
	heading = s.Of(s.FontWeight(s.Bold), s.FontSize(21))
	line    = s.Of(s.MaxLines(1), wide)
	panel   = s.Of(s.Background(s.Palette.Surface), s.Radius(12), s.Padding(14), s.Gap(10), s.Height(s.Fill))
)

func accountName(a mc.Account) string {
	if a.Name == "" {
		return a.Email
	}
	return a.Name
}
func title(v string) string {
	if v == "" {
		return "（无主题）"
	}
	return v
}

func sender(v string) string {
	if p, e := mail.ParseAddress(v); e == nil {
		if p.Name != "" {
			return p.Name
		}
		return p.Address
	}
	return v
}

func (a *app) switchMode(v string) {
	if a.locked.Peek() {
		return
	}
	a.stop()
	if v == "写邮件" && len(a.config.Peek().Accounts) == 0 {
		v = "添加邮箱"
	}
	if v == "添加发件身份" && len(a.config.Peek().Accounts) == 0 {
		v = "添加邮箱"
	}
	a.status.Set("")
	a.mode.Set(v)
}

func (a *app) view() {
	ui.OnCleanup(a.stop)
	ui.OnCleanup(a.stopPrefetch)
	ui.Shortcut(ui.Ctrl, ui.KeyN, func() {
		if a.mode.Peek() == "" {
			a.switchMode("写邮件")
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyR, func() {
		if a.mode.Peek() == "" {
			a.sync(false)
		}
	})
	ui.Column().Style(full, s.Background(s.Palette.Background), s.Padding(14), s.Gap(10)).Children(func() {
		ui.DynamicOn(a.mode.Get, func(v string) {
			switch v {
			case "":
				a.inbox()
			case "账户设置":
				a.settings()
			case "添加邮箱":
				a.addMailbox()
			case "添加发件身份", "编辑邮箱", "编辑发件身份":
				a.setup(v, "", "")
			default:
				a.compose(v)
			}
		})
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			if a.diskFailure {
				ui.Text("本地缓存不可用").Style(muted)
			}
			ui.Text(a.status).Style(muted, grow, s.MaxLines(2)).Selectable()
			ui.Show(func() bool { return a.pending.Get() != nil }, func() {
				ui.Button("仅重试归档").Disabled(a.locked).OnClick(func() {
					p := a.pending.Peek()
					ac, i := p.account, p.identity
					for _, item := range a.config.Peek().Accounts {
						if item.ID == ac.ID {
							ac = item
						}
					}
					for _, item := range a.config.Peek().Senders(ac) {
						if item.ID == i.ID {
							i = item
						}
					}
					a.run("归档", true, func(ctx context.Context) (func(), error) {
						raw := p.raw
						if p.id != "" {
							var e error
							raw, e = a.disk.SentBytes(ctx, p.id, ac, i)
							if e != nil {
								return nil, e
							}
						}
						err := a.client.SaveSent(ctx, ac, i, raw)
						if err == nil && p.id != "" {
							err = a.disk.FinishSent(context.WithoutCancel(ctx), p.id)
						}
						return func() { a.pending.Set(p.next) }, err
					})
				})
			})
		})
	})
}

func (a *app) inbox() {
	ui.Row().Style(wide, grow, s.Gap(12)).Children(func() {
		ui.Column().Style(s.Width(202), s.Height(s.Fill), s.Padding(8), s.Gap(12)).Children(func() {
			ui.Text("Mailvell").Style(heading, s.FontSize(26))
			ui.PrimaryButton("写邮件").Style(wide).Disabled(a.locked).OnClick(func() { a.switchMode("写邮件") })
			ui.Text("邮箱").Style(muted)
			ui.ScrollView().Style(wide, grow).Children(func() {
				ui.Column().Style(wide, s.Gap(6)).Children(func() {
					ui.Dynamic(func() {
						b := a.box.Get()
						for _, ac := range a.config.Get().Accounts {
							ui.Button(accountName(ac)).Style(wide, s.FontWeight(s.Bold), s.MaxLines(1)).Disabled(a.locked).OnClick(func() { a.open(ac, "INBOX") })
							if ac.ID != b.Account.ID {
								continue
							}
							fs := b.Folders
							if len(fs) == 0 {
								fs = []mc.Folder{{Name: "INBOX"}}
							}
							for _, f := range fs {
								name := f.Name
								if strings.EqualFold(name, "INBOX") {
									name = "收件箱"
								}
								el := ui.Button(name).Style(wide, s.MaxLines(1)).Disabled(a.locked).OnClick(func() { a.open(ac, f.Name) })
								if f.Name == b.Folder {
									el.Style(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
								}
							}
						}
					})
				})
			})
			for _, v := range []string{"添加邮箱", "添加发件身份", "账户设置"} {
				ui.Button(v).Style(wide).Disabled(a.locked).OnClick(func() { a.switchMode(v) })
			}
		})
		ui.Column().Disabled(a.locked).Style(panel, s.Width(322)).Children(func() {
			ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string { return a.box.Get().Folder }).Style(heading, grow, s.MaxLines(1))
				ui.Button("刷新").Disabled(a.locked).OnClick(func() { a.sync(false) })
			})
			ui.TextInput(a.query).Placeholder("搜索已加载的主题、发件人或收件人").Label("搜索").Style(wide)
			ui.List(func() []row { return a.box.Get().rows(a.query.Get()) }, func(r row) key { return r.Key }, func(r row, _ ui.ListRow) {
				ui.Column().Style(wide, s.Padding(10), s.PaddingLeft(10+float32(r.Depth)*12), s.Gap(5)).Children(func() {
					ui.Row().Style(wide, s.Gap(6), s.Align(s.Center)).Children(func() {
						if !r.Seen {
							ui.Text("●").Style(s.TextColor(s.Palette.Accent), s.FontSize(11))
						}
						ui.Text(sender(r.From)).Style(grow, s.FontWeight(s.Bold), s.MaxLines(1))
						if r.Cached {
							ui.Text("本地").Style(muted, s.FontSize(11))
						}
						ui.Text(r.Date.Local().Format("01/02 15:04")).Style(muted)
					})
					ui.Text(title(r.Subject)).Style(line)
				})
			}).Select(a.chosen).RowHeight(66).RowLabel(func(r row) string { return r.From + " " + r.Subject }).Label("邮件列表").Style(wide, grow)
			ui.Text(func() string {
				b := a.box.Get()
				n := 0
				for _, s := range b.Items {
					if s.Cached {
						n++
					}
				}
				return fmt.Sprintf("已加载 %d 封    ·    可离线阅读 %d 封", len(b.Items), n)
			}).Style(muted)
			ui.Show(func() bool { return a.box.Get().More }, func() { ui.Button("加载更早邮件").OnClick(func() { a.sync(true) }) })
		})
		ui.Column().Style(panel, grow, s.Padding(22)).Children(func() {
			ui.Dynamic(func() {
				if len(a.config.Get().Accounts) == 0 {
					ui.Text("欢迎使用 Mailvell").Style(heading)
					ui.Text("添加邮箱即可收发邮件，还可以为它添加独立发件身份。").Style(muted, wide)
					ui.PrimaryButton("设置邮箱").OnClick(func() { a.switchMode("添加邮箱") })
					return
				}
				b := a.box.Get()
				j := b.find(a.chosen.Get())
				if j < 0 {
					ui.Text("选择一封邮件").Style(heading)
					ui.Text("Ctrl + N  写邮件     Ctrl + R  刷新").Style(muted)
					return
				}
				r := b.Items[j]
				ui.Text(title(r.Subject)).Style(heading, wide, s.MaxLines(3)).Selectable()
				ui.Text(r.From+"   ·   "+r.Date.Local().Format("2006-01-02 15:04")).Style(wide, s.MaxLines(2)).Selectable()
				ui.Text("收件人  "+strings.TrimSpace(r.To+"  "+r.Cc)).Style(wide, muted, s.MaxLines(2)).Selectable()
				ui.Row().Style(s.Gap(6)).Children(func() {
					for _, v := range []string{"回复", "全部回复", "转发"} {
						ui.Button(v).Disabled(func() bool { return a.locked.Get() || a.message.Get() == nil }).OnClick(func() { a.switchMode(v) })
					}
					label := "标为已读"
					if r.Seen {
						label = "标为未读"
					}
					ui.Button(label).Disabled(a.locked).OnClick(func() { a.change("", "") })
				})
				ui.Row().Style(wide, s.Gap(6)).Children(func() {
					var opts []string
					for _, f := range b.Folders {
						if f.Name != b.Folder {
							opts = append(opts, f.Name)
						}
					}
					dest := ui.NewSignal("")
					ui.SelectNamed(dest, opts, func(v string) string {
						if v == "" {
							return "选择文件夹"
						}
						return v
					}).Label("目标文件夹").Style(grow)
					ui.Button("移动").Disabled(func() bool { return a.locked.Get() || dest.Get() == "" }).OnClick(func() { a.change(dest.Peek(), "") })
					ui.Button("归档").Disabled(a.locked).OnClick(func() { a.change("", "archive") })
					ui.Button("废纸篓").Disabled(a.locked).OnClick(func() { a.change("", "trash") })
				})
				m := a.message.Get()
				if m == nil || b.key(m.Summary) != a.chosen.Get() {
					ui.Button("读取正文").OnClick(func() { a.read(b.key(r)) })
					return
				}
				ui.ScrollView().Style(wide, grow).Children(func() {
					ui.Column().Style(wide, s.Gap(12)).Children(func() {
						for _, file := range m.Attachments {
							ui.Button("另存为 · " + file.Name).OnClick(func() { a.saveFile(file) })
						}
						ui.Text(m.Body).Style(wide, s.FontSize(16)).Selectable()
					})
				})
			})
		})
	})
	ui.Watch(a.chosen.Get, func(k, prev key) {
		if k.UID != 0 && k != prev && (a.message.Peek() == nil || prev.UID != 0) {
			if a.locked.Peek() {
				a.message.Set(nil)
				return
			}
			a.read(k)
		}
	})
}

func (a *app) saveFile(f mc.Attachment) {
	a.run("保存附件", true, func(ctx context.Context) (func(), error) {
		name := filepath.Base(f.Name)
		if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, "\\/:\r\n") {
			name = "attachment.bin"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存附件", DefaultPath: name})
		if err != nil || path == "" {
			return func() { a.status.Set("") }, err
		}
		return nil, os.WriteFile(path, f.Data, 0600)
	})
}
