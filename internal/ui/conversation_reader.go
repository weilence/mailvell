package ui

import (
	"context"
	"fmt"
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type conversationBody struct {
	message *mc.Message
	err     error
}

func (v *View) conversationReader(size ui.Reader[ui.Size], group *ui.Memo[[]Row], jump *ui.Signal[*Key]) {
	scroll := ui.NewScrollState()
	folder := ui.NewMemoFunc(v.state.Box.Get, func(a, b *Mailbox) bool {
		return a.Account.ID == b.Account.ID && a.Folder == b.Folder && slices.Equal(a.Folders, b.Folders)
	})
	bodies := ui.NewSignalFunc(map[Key]conversationBody{}, nil)
	var cancel context.CancelFunc
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	load := func(ctx context.Context, keys []Key) {
		if len(keys) == 0 || v.actions.LoadConversation == nil {
			return
		}
		v.actions.LoadConversation(ctx, keys, func(k Key, m *mc.Message, err error) {
			if ctx.Err() == nil {
				next := maps.Clone(bodies.Peek())
				next[k] = conversationBody{message: m, err: err}
				bodies.Set(next)
			}
		})
	}
	var scope context.Context
	ui.WatchFunc(func() []Key {
		if rows := group.Get(); len(rows) > 0 {
			return rows[0].Members
		}
		return nil
	}, func(current, previous []Key) {
		if cancel != nil {
			cancel()
		}
		scope, cancel = context.WithCancel(context.Background())
		if len(previous) > 0 && !slices.Contains(current, previous[0]) {
			scroll.ScrollTo(0, 0)
		}
		kept := make(map[Key]conversationBody)
		var missing []Key
		for _, k := range current {
			if body, ok := bodies.Peek()[k]; ok {
				kept[k] = body
			} else {
				missing = append(missing, k)
			}
		}
		bodies.Set(kept)
		load(scope, missing)
	}, slices.Equal[[]Key])
	ui.Text(func() string {
		if rows := group.Get(); len(rows) != 0 {
			return title(rows[0].Subject)
		}
		return ""
	}).Style(v.heading(), wide).Selectable()
	ui.Text(func() string { return fmt.Sprintf("会话 · %d 封邮件", len(group.Get())) }).Style(v.muted())
	ui.ScrollView().Label("会话邮件").TrackScroll(scroll).Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(8)).Children(func() {
			ui.ForStore(group.Get, func(r Row) Key { return r.Key }, func(row *ui.Store[Row]) {
				k := row.Peek().Key
				body := ui.NewMemo(func() conversationBody {
					if v.state.Chosen.Get() == k {
						if m := v.state.Message.Get(); m != nil && folder.Get().Key(m.Summary) == k {
							return conversationBody{message: m}
						}
					}
					return bodies.Get()[k]
				})
				v.conversationCard(size, folder, row, body, jump, func() {
					next := maps.Clone(bodies.Peek())
					delete(next, k)
					bodies.Set(next)
					load(scope, []Key{k})
				})
			})
		})
	})
}

func (v *View) conversationCard(size ui.Reader[ui.Size], folder *ui.Memo[*Mailbox], row *ui.Store[Row], body *ui.Memo[conversationBody], jump *ui.Signal[*Key], retry func()) {
	k := row.Peek().Key
	open := ui.NewSignal(true)
	var header ui.Element
	ui.Column().Style(wide, s.MinWidth(0), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.ButtonBase().Ref(&header).Style(flat, wide, s.Padding(10), s.Gap(8), s.Pressed(s.Background(s.Palette.SurfacePressed)),
			s.Hover(s.Background(s.Palette.SurfaceHover))).
			Label(func() string {
				if open.Get() {
					return "收起邮件 " + title(row.Get().Subject)
				}
				return "展开邮件 " + title(row.Get().Subject)
			}).
			Disabled(v.state.Locked).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			ui.Icon(func() *ui.SVG {
				if open.Get() {
					return expandedIcon
				}
				return collapsedIcon
			}).Style(v.muted())
			ui.Column().Style(grow, s.Gap(3)).Children(func() {
				ui.Text(func() string { return sender(row.Get().From) }).
					Style(wide, s.MaxLines(1), s.When(func() bool { return !row.Get().Seen }, s.FontWeight(s.Bold)))
				ui.Text(func() string { return title(row.Get().Subject) }).Style(v.muted(), line)
			})
			ui.Text(func() string { return row.Get().Date.Local().Format("2006-01-02 15:04") }).Style(v.muted())
		})
		ui.Show(open.Get, func() {
			ui.Column().Style(wide, s.Padding(10), s.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					r := row.Get().Summary
					b, content := folder.Get(), body.Get()
					v.toolbar(size, b, r, content.message)
					ui.Text(r.From).Style(wide, v.muted()).Selectable()
					v.recipients(r)
					ui.Divider()
					switch {
					case content.message != nil:
						v.messageContent(k, content.message)
					case content.err != nil:
						ui.Text("无法读取正文").Style(v.muted()).Tooltip(content.err.Error())
						ui.Button("重试读取").Disabled(v.state.Locked).OnClick(retry)
					default:
						ui.Text("正在读取正文…").Style(v.muted())
					}
				})
			})
		})
	})
	ui.Watch(jump.Get, func(target, _ *Key) {
		if target != nil && *target == k {
			open.Set(true)
			header.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
		}
	})
}
