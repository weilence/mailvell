package composer

import (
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
	Wide, Grow, Flat, Muted, Small s.Attr
}

type renderer struct {
	Styles
	actions Actions
}

func (c *Form) Render(actions Actions, styles Styles) {
	v := renderer{styles, actions}
	v.watch(c)
	ui.Column().Style(v.Wide, v.Grow, s.Padding(20, 24), s.Gap(10), s.MinHeight(0)).Children(func() {
		v.inputs(c)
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
	col := ui.Column().Disabled(c.Sending).Style(v.Wide, s.Gap(10), v.Grow, s.MinHeight(0))
	col.Children(func() {
		ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("发件人").Style(v.Muted, s.Width(60))
			ui.Select(c.From, c.Labels).Label("发件人").Style(v.Grow)
		})
		ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("收件人").Style(v.Muted, s.Width(60))
			ui.TextInput(c.To).Placeholder("多个地址用逗号分隔").Label("收件人").Style(v.Grow)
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
		body := ui.TextArea(c.Body).Placeholder("正文")
		body.Label("正文")
		body.Style(v.Wide, v.Grow, s.MinHeight(160))
		body.OnSubmit(func() {
			if v.actions.Send != nil {
				v.actions.Send(ui.Current())
			}
		})
	})
}

func (v renderer) textRow(label string, sig *ui.Signal[string]) {
	ui.Row().Style(v.Wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(v.Muted, s.Width(60))
		ui.TextInput(sig).Label(label).Style(v.Grow)
	})
}

func (v renderer) failure(c *Form) {
	ui.Show(func() bool { return c.Failure.Get() != "" }, func() {
		ui.Text(c.Failure).Style(v.Wide, s.TextColor(s.Palette.Danger), v.Small).Selectable()
	})
}

func (v renderer) buttons(c *Form) {
	ui.Row().Style(v.Wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Button("添加附件").Disabled(c.Sending).OnClick(func() {
			if v.actions.AddFiles != nil {
				v.actions.AddFiles(ui.Current())
			}
		})
		ui.Text(func() string {
			var names []string
			for _, f := range *c.Attachments.Get() {
				names = append(names, f.Name)
			}
			return strings.Join(names, "，")
		}).Style(v.Muted, v.Grow, s.MaxLines(2))
		ui.Show(func() bool { return len(*c.Attachments.Get()) > 0 }, func() {
			ui.Button("清空附件").Disabled(c.Sending).OnClick(func() {
				empty := []mail.Attachment{}
				c.Attachments.Set(&empty)
			})
		})
		ui.PrimaryButton("发送").Disabled(c.Sending).Tooltip(ui.ShortcutText(ui.Cmd, ui.KeyEnter) + " 在正文中发送").OnClick(func() {
			if v.actions.Send != nil {
				v.actions.Send(ui.Current())
			}
		})
	})
}
