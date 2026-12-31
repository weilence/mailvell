package composer

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
)

type Actions struct {
	Edited, Discard func()
	Send, AddFiles  func(*ui.Context)
}

type Styles struct {
	Wide, Grow, Flat, Muted, Small, Body s.Attr
	Attachment, Remove                   *ui.SVG
	Line, Fill, Accent                   s.Color
	FileSize                             func(int64) string
}

type renderer struct {
	Styles
	actions Actions
}

func (c *Form) Render(actions Actions, styles Styles) {
	v := renderer{styles, actions}
	v.watch(c)
	padding := s.Padding(14, 24)
	if c.Inline {
		padding = s.Padding(0)
	}
	ui.Column().Style(v.Wide, v.Grow, padding, s.Gap(6)).Children(func() {
		v.inputs(c)
		v.attachmentCards(c)
		v.notices(c)
		v.failure(c)
		v.buttons(c)
	})
	ui.AlertDialog(c.Confirming, "放弃未发送的邮件？", "邮件内容尚未发送。放弃后将删除本地草稿，无法恢复。",
		ui.AlertButton{Label: "继续编辑"},
		ui.AlertButton{Label: "放弃并关闭", Destructive: true, OnClick: func() {
			if actions.Discard != nil {
				actions.Discard()
			}
		}},
	)
}

func (v renderer) watch(c *Form) {
	edited := func() {
		if v.actions.Edited != nil {
			v.actions.Edited()
		}
	}
	ui.Watch(c.From.Get, func(_, _ string) { edited() })
	ui.Watch(c.To.Get, func(_, _ string) { edited() })
	ui.Watch(c.Cc.Get, func(_, _ string) { edited() })
	ui.Watch(c.Bcc.Get, func(_, _ string) { edited() })
	ui.Watch(c.Subject.Get, func(_, _ string) { edited() })
	ui.Watch(c.Quote.Get, func(_, _ string) { edited() })
	ui.Watch(c.Body.Get, func(_, _ string) { edited() })
	ui.Watch(c.Attachments.Get, func(_, _ *[]mail.Attachment) { edited() })
}

func (v renderer) notices(c *Form) {
	ui.Show(func() bool { return c.RecoveryInfo.Get() != "" }, func() {
		ui.Text(c.RecoveryInfo).Style(v.Wide, v.Muted).Selectable()
	})
	ui.Show(func() bool { return c.IdentityIssue() != "" }, func() {
		ui.Text(func() string { return c.IdentityIssue() }).Style(v.Wide, s.TextColor(s.Palette.Danger), v.Small).Selectable()
	})
	ui.Show(func() bool { return c.SaveError.Get() != "" }, func() {
		ui.Text(c.SaveError).Style(v.Wide, s.TextColor(s.Palette.Danger), v.Small).Selectable()
	})
}

func (v renderer) inputs(c *Form) {
	col := ui.Column().Disabled(c.Sending).Style(v.Wide, s.Gap(4), v.Grow, s.MinHeight(0))
	col.Children(func() {
		fields := func() {
			ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text("发件人").Style(v.Muted, s.Width(52))
				ui.Select(c.From, c.Labels).Label("发件人").Style(v.Grow, v.field())
			})
			ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text("收件人").Style(v.Muted, s.Width(52))
				ui.TextInput(c.To).Placeholder("多个地址用逗号分隔").Label("收件人").Style(v.Grow, v.field())
				ui.Button(func() string {
					if c.CcOpen.Get() {
						return "收起抄送/密送"
					}
					return "抄送/密送"
				}).Style(v.Flat).OnClick(func() { c.CcOpen.Set(!c.CcOpen.Peek()) })
			})
			ui.Show(c.CcOpen.Get, func() {
				v.textRow("抄送", c.Cc)
				v.textRow("密送", c.Bcc)
			})
			v.textRow("主题", c.Subject)
		}
		if c.Inline {
			// Leave room for the editor and send controls when CC/BCC opens.
			ui.ScrollView().Style(v.Wide, s.MaxHeight(108), s.MinHeight(38)).Children(fields)
		} else {
			fields()
		}
		ui.Divider().Style(v.Wide, s.Background(v.Line))
		body := ui.TextArea(c.Body).Placeholder("正文")
		body.Label("正文")
		body.Style(v.Wide, v.Grow, v.Body, s.LineHeight(1.6), s.Padding(8), s.BorderWidth(0), s.Background(s.Transparent), s.Focused(s.Background(v.Fill)))
		if c.Inline {
			body.AutoFocus()
		}
		body.OnSubmit(func() {
			if v.actions.Send != nil {
				v.actions.Send(ui.Current())
			}
		})
	})
}

func (v renderer) textRow(label string, sig *ui.Signal[string]) {
	ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(v.Muted, s.Width(52))
		ui.TextInput(sig).Label(label).Style(v.Grow, v.field())
	})
}

func (v renderer) failure(c *Form) {
	ui.Show(func() bool { return c.Failure.Get() != "" }, func() {
		ui.Text(c.Failure).Style(v.Wide, s.TextColor(s.Palette.Danger), v.Small).Selectable()
	})
}

func (v renderer) field() s.Attr {
	return s.Of(s.BorderWidth(0), s.Background(s.Transparent), s.PaddingX(6), s.Height(32), s.Focused(s.Background(v.Fill)))
}

func (v renderer) attachmentCards(c *Form) {
	ui.Show(func() bool { return len(*c.Attachments.Get()) > 0 }, func() {
		ui.ScrollView().Label("附件列表").Style(v.Wide, s.MaxHeight(62), s.MinHeight(38)).Disabled(c.Sending).Children(func() {
			ui.Row().Style(v.Wide, s.Wrap(true), s.Gap(7), s.PaddingRight(14)).Children(func() {
				ui.DynamicOn(c.Attachments.Get, func(files *[]mail.Attachment) {
					for i, f := range *files {
						ui.Row().Style(s.Width(178), s.Height(56), s.Gap(5), s.Align(s.Center), s.Background(v.Fill), s.Radius(11), s.Padding(8)).Children(func() {
							ui.Icon(v.Attachment).Style(s.FontSize(18), s.TextColor(v.Accent))
							ui.Column().Style(v.Grow).Children(func() {
								ui.Text(f.Name).Style(v.Small, s.MaxLines(1), v.Wide).Tooltip(f.Name)
								ui.Text(v.FileSize(int64(len(f.Data)))).Style(v.Muted, s.FontSize(11))
							})
							ui.Button("").Label("移除 "+f.Name).Tooltip("移除 "+f.Name).Style(v.Flat, s.Width(24), s.Height(26), s.Padding(0)).
								OnClick(func() {
									if c.Attachments.Peek() != files || c.Sending.Peek() {
										return
									}
									next := slices.Delete(slices.Clone(*files), i, i+1)
									c.Attachments.Set(&next)
								}).Children(func() { ui.Icon(v.Remove).Style(s.FontSize(14)) })
						})
					}
				})
			})
		})
	})
}

func (v renderer) buttons(c *Form) {
	ui.Row().Style(v.Wide, s.Align(s.Center), s.Gap(6)).Disabled(c.Sending).Children(func() {
		ui.Button("").Label("添加附件").Tooltip("添加附件").Style(v.Flat, s.Gap(5)).OnClick(func() {
			if v.actions.AddFiles != nil {
				v.actions.AddFiles(ui.Current())
			}
		}).Children(func() {
			ui.Icon(v.Attachment).Style(s.FontSize(17))
			if !c.Inline {
				ui.Text("添加附件").Style(v.Small)
			}
		})
		ui.Show(func() bool { return len(*c.Attachments.Get()) > 0 }, func() {
			ui.Button("清空附件").Style(v.Flat, v.Small).OnClick(func() { c.Attachments.Set(&[]mail.Attachment{}) })
		})
		ui.Show(func() bool { return c.Quote.Get() != "" }, func() {
			open := ui.NewSignal(false)
			b := ui.Button("引用原文").Style(v.Flat, v.Small).OnClick(func() { open.Set(!open.Peek()) })
			ui.Popover(b, open, func(panel ui.Element) {
				panel.Style(s.Width(360), s.Padding(12), s.Gap(8))
				ui.ScrollView().Style(v.Wide, s.MaxHeight(200)).Children(func() {
					ui.Text(strings.TrimSpace(c.Quote.Peek())).Style(v.Wide, v.Muted, s.PaddingRight(14)).Selectable()
				})
				ui.Button("移除引用").Disabled(c.Sending).OnClick(func() { open.Set(false); c.Quote.Set("") })
			})
		})
		ui.Box().Style(v.Grow)
		ui.PrimaryButton(func() string {
			if c.Sending.Get() {
				return "发送中…"
			}
			return "发送"
		}).Label("发送").Style(s.Height(36), s.PaddingX(18), s.Radius(9)).
			Tooltip(ui.ShortcutText(ui.Cmd, ui.KeyEnter) + " 在正文中发送").OnClick(func() {
			if v.actions.Send != nil {
				v.actions.Send(ui.Current())
			}
		})
	})
}
