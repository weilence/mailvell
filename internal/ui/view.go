package ui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail/codec"
)

// MyGo paints overlay scrollbars at the right edge. Reserve their track in mail content.
const mailScrollbarGutter = 14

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

	threadResume map[Key]Key
	headless     []HeadlessCard
}

func NewView(state *State, actions Actions) *View {
	return &View{
		state: state, actions: actions,
		threadResume: make(map[Key]Key),
	}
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

// windowTheme applies the stored interface scale to a window and keeps it in
// sync when the preference changes in another window.
func (v *View) windowTheme() {
	ui.Watch(v.state.TextSize.Get, func(_, _ string) { v.applyTextTheme(ui.Current()) })
}

func accountName(a account.Account) string {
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

func sender(v string) string { return codec.AddressDisplay(v, false) }

// Root is the main window content passed to MyGo's ui.View.
func (v *View) Root() {
	v.state.Win = ui.Current()
	for _, cleanup := range v.actions.Cleanups {
		ui.OnCleanup(cleanup)
	}
	v.windowTheme()
	ui.Watch(v.state.Appearance.Get, func(value, prev string) {
		if prev != "" && value != prev && v.actions.ApplyTheme != nil {
			v.actions.ApplyTheme(value)
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyComma, v.openSettings)
	compose := func() {
		if !v.state.Locked.Peek() && v.actions.NewMessage != nil {
			v.actions.NewMessage()
		}
	}
	refresh := func() {
		if !v.state.Locked.Peek() && v.actions.Sync != nil {
			v.actions.Sync(false)
		}
	}
	ui.Shortcut(ui.Cmd, ui.KeyN, compose)
	ui.Shortcut(ui.Cmd, ui.KeyR, refresh)
	if ui.Cmd != ui.Ctrl {
		ui.Shortcut(ui.Ctrl, ui.KeyN, compose)
		ui.Shortcut(ui.Ctrl, ui.KeyR, refresh)
	}
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		if CustomTitleBar {
			v.windowBar()
		}
		v.loginWarning()
		ui.Show(func() bool { return len(v.state.Config.Get().Accounts) > 0 }, v.inbox, v.welcome)
	})
}

func (v *View) syncNotices() {
	ctx := ui.Current()
	ui.Watch(v.state.Status.Get, func(message, previous string) {
		if message == previous || message == "" || message == "就绪" ||
			v.state.StatusKind.Peek() != StatusPlain || strings.HasSuffix(message, "…") ||
			message == "已从本地读取" || message == "读取邮件完成" || strings.HasPrefix(message, "待同步 ") ||
			message == "待同步操作已完成" || strings.HasPrefix(message, "已同步 ") ||
			message == "已更新本地，等待同步" || strings.HasPrefix(message, "加载更早邮件失败") {
			return
		}
		ctx.AddToast(ui.Toast{ID: "mail-operation", Title: message})
	})
	if v.actions.CacheAvailable != nil && !v.actions.CacheAvailable() {
		ui.Text("本地缓存异常").Style(v.muted()).Tooltip("部分离线邮件或待归档副本可能无法读取")
	}
	ui.Show(v.state.SyncFailed.Get, func() {
		ui.Text("同步未完成").Style(s.TextColor(s.Palette.Danger)).Tooltip("正在显示已有内容，请检查网络或账户设置后刷新")
		ui.Show(func() bool { return v.state.StatusKind.Get() == StatusSyncFailed }, func() {
			ui.Text(v.state.Status).Style(v.muted(), wide, s.MaxLines(2)).Tooltip(v.state.Status.Get).Selectable()
		})
	})
	// A normal queued read or move needs no notification.
	ui.Show(func() bool {
		return v.state.QueueFailed.Get() > 0 || v.state.QueuePending.Get() > 0 && (v.state.QueueWait.Get() != "" || v.state.SyncFailed.Get())
	}, func() {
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
		}).Style(v.muted(), wide, s.MaxLines(2)).Tooltip(func() string {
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
}

func (v *View) inbox() {
	groups := v.threadGroups()
	jump := ui.NewSignal[*Key](nil)
	ui.Split(v.state.SideWidth, v.sidebar, func() {
		ui.Split(v.state.ListWidth, func() { v.messageList(groups, jump) }, func() { v.reader(groups, jump) }).Limits(ui.SplitLimits{FirstMin: 280, FirstMax: 580, SecondMin: 440}).Reset(DefaultList).Label("邮件列表宽度").Style(full)
	}).Limits(ui.SplitLimits{FirstMin: 174, FirstMax: 360, SecondMin: 724}).Reset(DefaultSide).Label("邮箱导航宽度").Style(wide, grow)
	// Do not start a read (and mark it seen) while the page cannot display it.
	type selection struct {
		k     Key
		ready bool
	}
	var delivered Key
	ui.Watch(func() selection {
		return selection{v.state.Chosen.Get(), v.actions.NewReaderView == nil || v.state.readerReady.Get()}
	}, func(next, _ selection) {
		if next.k.UID != 0 && !next.ready {
			return
		}
		if v.actions.SelectionChanged != nil && delivered != next.k {
			prev := delivered
			delivered = next.k
			v.actions.SelectionChanged(delivered, prev)
		}
	})
}

func (v *View) loginWarning() {
	if v.actions.PlainStorage {
		ui.Text("明文模式 · 邮件和登录凭证保存在本机，能读取文件的程序可访问邮箱。").Style(wide, s.Padding(8), s.TextColor(s.Palette.Danger))
	}
}
