package ui

import (
	"fmt"
	"net/mail"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

var (
	wide  = s.Width(s.Fill)
	grow  = s.Of(s.Grow(1), s.MinHeight(0), s.MinWidth(0))
	full  = s.Of(wide, s.Height(s.Fill))
	line  = s.Of(s.MaxLines(1), wide)
	panel = s.Of(s.Background(s.Palette.Surface), s.Radius(12), s.Padding(14), s.Gap(10), s.Height(s.Fill))
)

// View renders the native MyGo windows from a State and typed callbacks. It
// owns no background work and never mutates application state directly.
type View struct {
	state   *State
	actions Actions
}

func NewView(state *State, actions Actions) *View {
	return &View{state: state, actions: actions}
}

// font returns a text size that follows the user's font preference.
func (v *View) font(px float32) s.Attr {
	return s.FontSize(func() float32 { return px * TextSizeScale(v.state.TextSize.Get()) })
}

func (v *View) muted() s.Attr {
	return s.Of(s.TextColor(s.Palette.TextMuted), v.font(13))
}

func (v *View) heading() s.Attr {
	return s.Of(s.FontWeight(s.Bold), v.font(21))
}

// applyTextTheme scales the window's default text and controls while keeping
// the desktop's accessibility preferences.
func (v *View) applyTextTheme(c *ui.Context) {
	scale := TextSizeScale(v.state.TextSize.Peek())
	light, dark := *ui.LightTheme(), *ui.DarkTheme()
	light.FontSize *= scale
	dark.FontSize *= scale
	prefs := c.Preferences()
	c.SetThemes(light.WithPreferences(prefs), dark.WithPreferences(prefs))
}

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

// Root is the main window content passed to MyGo's ui.View.
func (v *View) Root() {
	v.state.Win = ui.Current()
	for _, cleanup := range v.actions.Cleanups {
		ui.OnCleanup(cleanup)
	}
	ui.Watch(v.state.TextSize.Get, func(_, _ string) { v.applyTextTheme(ui.Current()) })
	ui.Watch(v.state.Appearance.Get, func(value, prev string) {
		if prev != "" && value != prev && v.actions.ApplyTheme != nil {
			v.actions.ApplyTheme(value)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyN, func() {
		if v.state.Mode.Peek() == "" && v.actions.NewMessage != nil {
			v.actions.NewMessage()
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyR, func() {
		if v.state.Mode.Peek() == "" && v.actions.Sync != nil {
			v.actions.Sync(false)
		}
	})
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		v.windowBar()
		ui.DynamicOn(v.state.Mode.Get, func(mode string) {
			switch mode {
			case "":
				v.inbox()
			case "设置":
				v.settings()
			case "添加邮箱":
				v.addMailbox()
			case "添加发件身份", "编辑邮箱", "编辑发件身份":
				v.setup(mode, "", "")
			}
		})
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center), s.Padding(5, 12), s.Background(s.Palette.Surface)).Children(func() {
			if !v.actions.CacheAvailable() {
				ui.Text("本地缓存异常").Style(v.muted()).Tooltip("部分离线邮件或待归档副本可能无法读取")
			}
			ui.Show(v.state.SyncFailed.Get, func() {
				ui.Text("同步未完成").Style(s.TextColor(s.Palette.Danger)).Tooltip("正在显示已有内容，请检查网络或账户设置后刷新")
			})
			ui.Text(v.state.Status).Style(v.muted(), grow, s.MaxLines(2)).Selectable()
			ui.Show(func() bool { return v.state.QueuePending.Get()+v.state.QueueFailed.Get() > 0 }, func() {
				ui.Text(func() string {
					pending, failed := v.state.QueuePending.Get(), v.state.QueueFailed.Get()
					if failed > 0 {
						text := fmt.Sprintf("%d 项操作未同步", failed)
						if pending > 0 {
							text = fmt.Sprintf("待同步 %d 项，%d 项未同步", pending, failed)
						}
						if reason := v.state.QueueReason.Get(); reason != "" {
							text += "：" + reason
						}
						return text
					}
					return fmt.Sprintf("待同步 %d 项", pending)
				}).Style(v.muted(), s.MaxWidth(420), s.MaxLines(2)).Tooltip(func() string {
					if reason := v.state.QueueReason.Get(); reason != "" {
						return reason
					}
					if wait := v.state.QueueWait.Get(); wait != "" {
						return "尚未同步：" + wait
					}
					return "操作已保存到本地，正在等待同步"
				})
				ui.Button("重试").Disabled(v.state.Locked).Tooltip("立即重试待同步操作").OnClick(func() {
					if v.actions.RetryQueue != nil {
						v.actions.RetryQueue()
					}
				})
				ui.Show(func() bool { return v.state.QueueFailed.Get() > 0 }, func() {
					ui.Button("放弃未同步").Disabled(v.state.Locked).Tooltip("放弃未完成的待同步操作；放弃后刷新会显示服务器上的状态").OnClick(func() {
						if v.actions.AbandonQueue != nil {
							v.actions.AbandonQueue()
						}
					})
				})
			})
			ui.Show(func() bool { return v.state.Pending.Get() }, func() {
				ui.Text("已发送，归档待确认").Style(v.muted()).Tooltip("邮件已被 SMTP 接受，请勿重复发送")
				ui.Button("仅重试归档").Disabled(v.state.Locked).OnClick(func() {
					if v.actions.RetryArchive != nil {
						v.actions.RetryArchive()
					}
				})
			})
		})
		ui.Watch(v.state.Discard.Get, func(open, _ bool) {
			if !open && v.actions.DiscardDismissed != nil {
				v.actions.DiscardDismissed()
			}
		})
		ui.AlertDialog(v.state.Discard, "放弃未发送的回复？", "回复内容尚未发送，放弃后将删除本地草稿，无法恢复。",
			ui.AlertButton{Label: "继续编辑"},
			ui.AlertButton{Label: "放弃修改", Destructive: true, OnClick: func() {
				if v.actions.ConfirmDiscardInline != nil {
					v.actions.ConfirmDiscardInline()
				}
			}},
		)
	})
}

func (v *View) inbox() {
	ui.Split(v.state.SideWidth, v.sidebar, func() {
		ui.Split(v.state.ListWidth, v.messageList, v.reader).Limits(ui.SplitLimits{FirstMin: 280, FirstMax: 580, SecondMin: 440}).Reset(DefaultList).Label("邮件列表宽度").Style(full)
	}).Limits(ui.SplitLimits{FirstMin: 174, FirstMax: 360, SecondMin: 724}).Reset(DefaultSide).Label("邮箱导航宽度").Style(wide, grow)
	ui.Watch(v.state.Chosen.Get, func(k, prev Key) {
		if v.actions.SelectionChanged != nil {
			v.actions.SelectionChanged(k, prev)
		}
	})
}
