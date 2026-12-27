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
	wide  = s.Width(s.Fill)
	grow  = s.Of(s.Grow(1), s.MinHeight(0), s.MinWidth(0))
	full  = s.Of(wide, s.Height(s.Fill))
	line  = s.Of(s.MaxLines(1), wide)
	panel = s.Of(s.Background(s.Palette.Surface), s.Radius(12), s.Padding(14), s.Gap(10), s.Height(s.Fill))
)

// font returns a text size that follows the user's font preference.
func (a *app) font(px float32) s.Attr {
	return s.FontSize(func() float32 { return px * textSizeScale(a.textSize.Get()) })
}

func (a *app) muted() s.Attr {
	return s.Of(s.TextColor(s.Palette.TextMuted), a.font(13))
}

func (a *app) heading() s.Attr {
	return s.Of(s.FontWeight(s.Bold), a.font(21))
}

// applyTextTheme scales the window's default text and controls while keeping
// the desktop's accessibility preferences.
func (a *app) applyTextTheme(c *ui.Context) {
	scale := textSizeScale(a.textSize.Peek())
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

func (a *app) switchMode(v string) {
	a.enterMode(v, "")
}

// enterMode switches the page and remembers where a form's Cancel returns.
// A dirty inline reply needs confirmation before leaving it behind.
func (a *app) enterMode(v, back string) {
	if a.locked.Peek() {
		return
	}
	if a.inline.Peek() != nil {
		a.askDiscardInline(func() { a.enterModeNow(v, back) })
		return
	}
	a.enterModeNow(v, back)
}

func (a *app) enterModeNow(v, back string) {
	a.stop()
	a.status.Set("")
	a.back = back
	a.mode.Set(v)
}

func (a *app) cancelForm() {
	a.enterMode(a.back, "")
}

func (a *app) view() {
	a.win = ui.Current()
	a.applyCacheLimits()
	ui.OnCleanup(a.stop)
	ui.OnCleanup(a.stopSync)
	ui.OnCleanup(a.stopPrefetch)
	ui.OnCleanup(a.stopQueue)
	ui.OnCleanup(a.stopSearch)
	ui.OnCleanup(a.cancelCacheUsageReads)
	ui.Watch(a.textSize.Get, func(_, _ string) { a.applyTextTheme(ui.Current()) })
	ui.Watch(a.appearance.Get, func(v, prev string) {
		if prev != "" && v != prev && a.applyTheme != nil {
			a.applyTheme(v)
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyN, func() {
		if a.mode.Peek() == "" {
			a.newMessage()
		}
	})
	ui.Shortcut(ui.Ctrl, ui.KeyR, func() {
		if a.mode.Peek() == "" {
			a.sync(false)
		}
	})
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		a.windowBar()
		ui.DynamicOn(a.mode.Get, func(v string) {
			switch v {
			case "":
				a.inbox()
			case "设置":
				a.settings()
			case "添加邮箱":
				a.addMailbox()
			case "添加发件身份", "编辑邮箱", "编辑发件身份":
				a.setup(v, "", "")
			}
		})
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center), s.Padding(5, 12), s.Background(s.Palette.Surface)).Children(func() {
			if a.diskFailure {
				ui.Text("本地缓存异常").Style(a.muted()).Tooltip("部分离线邮件或待归档副本可能无法读取")
			}
			ui.Show(a.syncFailed.Get, func() {
				ui.Text("同步未完成").Style(s.TextColor(s.Palette.Danger)).Tooltip("正在显示已有内容，请检查网络或账户设置后刷新")
			})
			ui.Text(a.status).Style(a.muted(), grow, s.MaxLines(2)).Selectable()
			ui.Show(func() bool { return a.queuePending.Get()+a.queueFailed.Get() > 0 }, func() {
				ui.Text(func() string {
					pending, failed := a.queuePending.Get(), a.queueFailed.Get()
					if failed > 0 {
						text := fmt.Sprintf("%d 项操作未同步", failed)
						if pending > 0 {
							text = fmt.Sprintf("待同步 %d 项，%d 项未同步", pending, failed)
						}
						if reason := a.queueReason.Get(); reason != "" {
							text += "：" + reason
						}
						return text
					}
					return fmt.Sprintf("待同步 %d 项", pending)
				}).Style(a.muted(), s.MaxWidth(420), s.MaxLines(2)).Tooltip(func() string {
					if reason := a.queueReason.Get(); reason != "" {
						return reason
					}
					if wait := a.queueWait.Get(); wait != "" {
						return "尚未同步：" + wait
					}
					return "操作已保存到本地，正在等待同步"
				})
				ui.Button("重试").Disabled(a.locked).Tooltip("立即重试待同步操作").OnClick(func() { a.retryQueue() })
				ui.Show(func() bool { return a.queueFailed.Get() > 0 }, func() {
					ui.Button("放弃未同步").Disabled(a.locked).Tooltip("放弃未完成的待同步操作；放弃后刷新会显示服务器上的状态").OnClick(func() { a.abandonQueue() })
				})
			})
			ui.Show(func() bool { return a.pending.Get() != nil }, func() {
				ui.Text("已发送，归档待确认").Style(a.muted()).Tooltip("邮件已被 SMTP 接受，请勿重复发送")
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
		ui.Watch(a.discard.Get, func(open, _ bool) {
			if !open {
				a.discardAction = nil
			}
		})
		ui.AlertDialog(a.discard, "放弃未发送的回复？", "回复内容尚未发送，放弃后将删除本地草稿，无法恢复。",
			ui.AlertButton{Label: "继续编辑"},
			ui.AlertButton{Label: "放弃修改", Destructive: true, OnClick: func() {
				next := a.discardAction
				a.discardAction = nil
				a.discard.Set(false)
				if inline := a.inline.Peek(); inline != nil {
					inline.discardLocalDraft()
				}
				a.inline.Set(nil)
				if next != nil {
					next()
				}
			}},
		)
	})
}

func (a *app) inbox() {
	ui.Split(a.sideWidth, a.sidebar, func() {
		ui.Split(a.listWidth, a.messageList, a.reader).Limits(ui.SplitLimits{FirstMin: 280, FirstMax: 580, SecondMin: 440}).Reset(defaultList).Label("邮件列表宽度").Style(full)
	}).Limits(ui.SplitLimits{FirstMin: 174, FirstMax: 360, SecondMin: 724}).Reset(defaultSide).Label("邮箱导航宽度").Style(wide, grow)
	ui.Watch(a.chosen.Get, a.selectionChanged)
}

// selectionChanged loads the chosen mail after guarding a dirty inline
// reply. Changing the selection away from the replied mail asks first and
// puts the highlight back until the user decides.
func (a *app) selectionChanged(k, prev key) {
	a.syncPicked(k)
	if inline := a.inline.Peek(); inline != nil && k != prev && k.UID != 0 && k != inline.target {
		if inline.dirty() {
			a.chosen.Set(prev)
			a.askDiscardInline(func() { a.chosen.Set(k) })
			return
		}
		a.inline.Set(nil)
	}
	if k != prev && a.readerScroll != nil {
		a.readerScroll.ScrollTo(0, 0)
	}
	if k.UID != 0 && k != prev && (a.message.Peek() == nil || prev.UID != 0) {
		if m := a.message.Peek(); m != nil && a.box.Peek().key(m.Summary) == k {
			return
		}
		if a.locked.Peek() {
			a.message.Set(nil)
			return
		}
		a.read(k)
	}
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
