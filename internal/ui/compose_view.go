package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// ComposerContent returns the window content for a standalone compose editor.
func (v *View) ComposerContent(c *Composer) func() {
	return func() { v.composerWindow(c) }
}

func (v *View) composerWindow(c *Composer) {
	c.Context = ui.Current()
	ui.OnCleanup(func() {
		if v.actions.ComposerClosed != nil {
			v.actions.ComposerClosed(c)
		}
	})
	v.watchComposer(c)
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		v.composerWindowBar(c)
		ui.Column().Style(wide, grow, s.Padding(20, 24), s.Gap(10), s.MinHeight(0)).Children(func() {
			v.composerInputs(c, false)
			v.composerNotices(c)
			v.composerError(c)
			v.composerActions(c)
		})
		ui.AlertDialog(c.Confirming, "放弃未发送的邮件？", "邮件内容尚未发送。放弃后将删除本地草稿，无法恢复。",
			ui.AlertButton{Label: "继续编辑"},
			ui.AlertButton{Label: "放弃并关闭", Destructive: true, OnClick: func() {
				if v.actions.ComposerDiscard != nil {
					v.actions.ComposerDiscard(c)
				}
			}},
		)
	})
}

func (v *View) composerWindowBar(c *Composer) {
	ui.Row().Style(wide, s.Height(36), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().DragWindow().Style(grow, s.Height(s.Fill), s.PaddingLeft(14), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(mailIcon).Style(s.FontSize(18), s.TextColor(s.Palette.Accent))
			ui.Text(c.WindowTitle()).Style(v.font(15), s.FontWeight(s.Bold))
		})
		ui.Button("").Label("最小化").Tooltip("最小化").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			if c.Window != nil {
				c.Window.Minimize()
			}
		}).Children(func() { ui.Icon(minimizeIcon).Style(s.FontSize(16)) })
		ui.Button("").Label("关闭").Tooltip("关闭窗口").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			if v.actions.ComposerRequestClose != nil {
				v.actions.ComposerRequestClose(c)
			}
		}).Children(func() { ui.Icon(closeIcon).Style(s.FontSize(16)) })
	})
}

func (v *View) inlineComposer(c *Composer) {
	c.Context = ui.Current()
	v.watchComposer(c)
	ui.Column().Style(wide, s.Gap(10), s.Padding(16), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
			ui.Text(c.Mode).Style(v.font(16), s.FontWeight(s.Bold), grow)
			ui.Button("放弃").Style(flat).Disabled(c.Sending).OnClick(func() {
				if v.actions.DiscardInline != nil {
					v.actions.DiscardInline()
				}
			})
		})
		v.composerInputs(c, true)
		v.composerNotices(c)
		v.composerError(c)
		v.composerActions(c)
	})
}

func (v *View) watchComposer(c *Composer) {
	edited := func() {
		if v.actions.ComposerEdited != nil {
			v.actions.ComposerEdited(c)
		}
	}
	ui.Watch(c.From.Get, func(_, _ string) { edited() })
	ui.Watch(c.To.Get, func(_, _ string) { edited() })
	ui.Watch(c.Cc.Get, func(_, _ string) { edited() })
	ui.Watch(c.Bcc.Get, func(_, _ string) { edited() })
	ui.Watch(c.Subject.Get, func(_, _ string) { edited() })
	ui.Watch(c.Body.Get, func(_, _ string) { edited() })
	ui.Watch(c.Attachments.Get, func(_, _ *[]mc.Attachment) { edited() })
}

func (v *View) composerNotices(c *Composer) {
	ui.Show(func() bool { return c.RecoveryInfo.Get() != "" }, func() {
		ui.Text(c.RecoveryInfo).Style(wide, v.muted()).Selectable()
	})
	ui.Show(func() bool { return c.IdentityIssue() != "" }, func() {
		ui.Text(func() string { return c.IdentityIssue() }).Style(wide, s.TextColor(s.Palette.Danger), v.font(13)).Selectable()
	})
	ui.Show(func() bool { return c.SaveError.Get() != "" }, func() {
		ui.Text(c.SaveError).Style(wide, s.TextColor(s.Palette.Danger), v.font(13)).Selectable()
	})
}

func (v *View) composerInputs(c *Composer, inline bool) {
	col := ui.Column().Disabled(c.Sending).Style(wide, s.Gap(10))
	if !inline {
		col.Style(grow, s.MinHeight(0))
	}
	col.Children(func() {
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("发件人").Style(v.muted(), s.Width(60))
			ui.Select(c.From, c.Labels).Label("发件人").Style(grow)
		})
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("收件人").Style(v.muted(), s.Width(60))
			ui.TextInput(c.To).Placeholder("多个地址用逗号分隔").Label("收件人").Style(grow)
			ui.Button(func() string {
				if c.CcOpen.Get() {
					return "收起抄送/密送"
				}
				return "抄送/密送"
			}).Style(flat).OnClick(func() { c.CcOpen.Set(!c.CcOpen.Peek()) })
		})
		ui.Show(c.CcOpen.Get, func() {
			v.composerTextRow(c, "抄送", c.Cc)
			v.composerTextRow(c, "密送", c.Bcc)
		})
		v.composerTextRow(c, "主题", c.Subject)
		body := ui.TextArea(c.Body).Placeholder("正文")
		body.Label("正文")
		if inline {
			body.Lines(6, 16).Style(wide)
		} else {
			body.Style(wide, grow, s.MinHeight(160))
		}
		body.OnSubmit(func() {
			if v.actions.ComposerSend != nil {
				v.actions.ComposerSend(c, ui.Current())
			}
		})
	})
}

func (v *View) composerTextRow(c *Composer, label string, sig *ui.Signal[string]) {
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(v.muted(), s.Width(60))
		ui.TextInput(sig).Label(label).Style(grow)
	})
}

func (v *View) composerError(c *Composer) {
	ui.Show(func() bool { return c.Failure.Get() != "" }, func() {
		ui.Text(c.Failure).Style(wide, s.TextColor(s.Palette.Danger), v.font(13)).Selectable()
	})
}

func (v *View) composerActions(c *Composer) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Button("添加附件").Disabled(c.Sending).OnClick(func() {
			if v.actions.ComposerAddFiles != nil {
				v.actions.ComposerAddFiles(c, ui.Current())
			}
		})
		ui.Text(func() string {
			var names []string
			for _, f := range *c.Attachments.Get() {
				names = append(names, f.Name)
			}
			return strings.Join(names, "，")
		}).Style(v.muted(), grow, s.MaxLines(2))
		ui.Show(func() bool { return len(*c.Attachments.Get()) > 0 }, func() {
			ui.Button("清空附件").Disabled(c.Sending).OnClick(func() {
				empty := []mc.Attachment{}
				c.Attachments.Set(&empty)
			})
		})
		ui.PrimaryButton("发送").Disabled(c.Sending).Tooltip("Ctrl + Enter 在正文中发送").OnClick(func() {
			if v.actions.ComposerSend != nil {
				v.actions.ComposerSend(c, ui.Current())
			}
		})
	})
}
