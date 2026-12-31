package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/ui/composer"
)

type InlineDraft struct {
	Target               Key
	Form                 *composer.Form
	Actions              composer.Actions
	Close, PopOut, Leave func()
}

func (c *conversation) locateCurrent() {
	if card := c.find(c.selected); card != nil {
		c.resume = nil
		c.focus++
		card.open = true
		c.publish()
	}
}

func (c *conversation) readAndReply(rows *ui.Memo[[]Row], mount func()) {
	v := c.view
	st := v.state
	// Keep one WebView alive as the reply editor is resized or dismissed.
	height := ui.NewSignal(float32(340))
	closed := func() bool { return st.InlineDraft.Get() == nil }
	ui.Watch(func() *InlineDraft {
		d := st.InlineDraft.Get()
		if d != nil && !d.Form.Sending.Get() && !slices.ContainsFunc(rows.Get(), func(r Row) bool { return r.Key == d.Target }) {
			return d
		}
		return nil
	}, func(d, _ *InlineDraft) {
		if d != nil {
			d.Leave()
		}
	})
	current := func() string {
		k := st.Chosen.Get()
		for _, r := range rows.Get() {
			if r.Key == k {
				return sender(r.From)
			}
		}
		return ""
	}
	unavailable := func() bool {
		m := st.Message.Get()
		return st.Locked.Get() || m == nil || st.Box.Get().Key(m.Summary) != st.Chosen.Get()
	}
	resume := func(mode string) bool {
		m := st.Message.Get()
		if m == nil || st.Box.Get().Key(m.Summary) != st.Chosen.Get() {
			return false
		}
		for _, draft := range st.LocalDrafts.Get() {
			if draft.Parked && draft.Mode == mode && draft.Matches(st.Box.Get(), m.Summary) {
				return true
			}
		}
		return false
	}
	start := func(mode string) {
		k := st.Chosen.Peek()
		if c.selected != k || unavailable() {
			return
		}
		c.locateCurrent()
		v.actions.RespondInline(k, st.Message.Peek(), mode)
	}
	ui.SplitVertical(height, func() {
		ui.Column().Style(full).Children(func() {
			mount()
			ui.Show(closed, func() {
				ui.Row().Style(wide, s.Justify(s.Center), s.PaddingTop(6)).Children(func() {
					ui.Row().Style(s.Background(mailGroup), s.BorderWidth(1), s.BorderColor(mailLine), s.Padding(5), s.Radius(24), s.Gap(2), s.MaxWidth(390), s.Wrap(true), s.Justify(s.Center)).Disabled(unavailable).Children(func() {
						for _, op := range []struct {
							mode string
							icon *ui.SVG
						}{{"回复", replyIcon}, {"全部回复", replyAllIcon}, {"转发", forwardIcon}} {
							b := ui.ButtonBase().Label("内联"+op.mode).Tooltip(func() string {
								if resume(op.mode) {
									return "继续编辑此封邮件的" + op.mode + "草稿"
								}
								return "在阅读区" + op.mode
							}).
								Style(flat, s.PaddingX(11), s.Gap(5), s.Height(34), s.Radius(18), v.font(13), s.TextColor(mailMuted), s.Hover(s.Background(mailHover))).
								OnClick(func() { start(op.mode) })
							if op.mode == "回复" {
								b.Style(s.Background(s.Hex("#3066d5")), s.TextColor(s.Hex("#ffffff")), s.Hover(s.Background(s.Hex("#2556c4"))))
							}
							b.Children(func() {
								ui.Icon(op.icon).Style(s.FontSize(16))
								ui.Text(func() string {
									if resume(op.mode) {
										return "继续" + op.mode
									}
									return op.mode
								})
								if op.mode == "回复" {
									ui.Text(current).Style(s.MaxWidth(76), s.MaxLines(1)).TooltipTruncated()
								}
							})
						}
						v.threadDraftMenu(rows)
					})
				})
			})
		})
	}, func() {
		ui.DynamicOn(st.InlineDraft.Get, func(d *InlineDraft) {
			if d == nil {
				return
			}
			ui.Column().Style(full, s.PaddingY(4), s.Gap(4)).Children(func() {
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text(d.Form.Mode+" · 草稿").Style(v.font(13), s.FontWeight(s.Semibold), s.TextColor(mailAccent))
					ui.Text(d.Form.To).Style(v.muted(), grow, s.MaxLines(1)).TooltipTruncated()
					iconAction(maximizeIcon, "在独立窗口编辑").Disabled(d.Form.Sending).OnClick(d.PopOut)
					iconAction(closeIcon, "关闭草稿").Disabled(d.Form.Sending).OnClick(d.Close)
				})
				d.Form.Render(d.Actions, v.composeStyles())
			})
		})
	}).Second().Limits(ui.SplitLimits{FirstMin: 100, SecondMin: 265, SecondMax: 660}).Gap(5).Reset(340).Collapsed(closed).Label("回复区高度").Style(wide, grow)
}

// LocalDraft is a summary for the account’s Drafts folder. Bodies and attachments stay in the editor.
type LocalDraft struct {
	ID, AccountID, Mode, Subject, To string
	Parked                           bool
	Target                           Key
	Source                           storage.DraftSource
}

func (d LocalDraft) Matches(b *Mailbox, m mail.Summary) bool {
	s := d.Source
	return d.Target == b.Key(m) && s.UID != 0 && s.UID == uint32(m.UID) && s.Validity == m.Validity && s.Folder == b.Folder && s.Scope == storage.Scope(b.Account) &&
		s.RemoteID == m.RemoteID && s.MessageID == m.MessageID &&
		(s.Validity != 0 || s.RemoteID != "" || s.MessageID != "")
}

// The thread can reopen on a different unread message. Offer its other drafts
// only while reading, and recheck the menu selection before moving to the source.
func (v *View) threadDraftMenu(rows *ui.Memo[[]Row]) {
	if v.actions.OpenLocalDraft == nil {
		return
	}
	st := v.state
	others := ui.NewMemoFunc(func() []LocalDraft {
		var list []LocalDraft
		for _, d := range st.LocalDrafts.Get() {
			if !d.Parked || d.Target == st.Chosen.Get() {
				continue
			}
			for _, r := range rows.Get() {
				if r.Key == d.Target && d.Matches(st.Box.Get(), r.Summary) {
					list = append(list, d)
					break
				}
			}
		}
		return list
	}, slices.Equal[[]LocalDraft])
	ui.Show(func() bool { return len(others.Get()) > 0 }, func() {
		ui.Button("继续草稿").Tooltip("继续编辑此会话中其他邮件的草稿").Style(flat, v.font(13), s.TextColor(mailAccent)).
			Menu(func(menu *ui.Menu) {
				for _, d := range others.Peek() {
					menu.Item(d.detail()).OnClick(func() {
						if st.Locked.Peek() || st.InlineDraft.Peek() != nil || !slices.Contains(others.Peek(), d) {
							return
						}
						st.Chosen.Set(d.Target)
						v.actions.OpenLocalDraft(d.ID)
					})
				}
			})
	})
}
