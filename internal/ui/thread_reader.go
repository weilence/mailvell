package ui

import (
	"context"
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type threadBody struct {
	message *mc.Message
	err     error
}

func (v *View) threadReader(size ui.Reader[ui.Size], group *ui.Memo[[]Row], jump *ui.Signal[*Key]) {
	scroll := ui.NewScrollState()
	folder := ui.NewMemoFunc(v.state.Box.Get, func(a, b *Mailbox) bool {
		return a.Account.ID == b.Account.ID && a.Folder == b.Folder && slices.Equal(a.Folders, b.Folders)
	})
	bodies := ui.NewSignalFunc(map[Key]threadBody{}, nil)
	var cancel context.CancelFunc
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	load := func(ctx context.Context, keys []Key) {
		if len(keys) == 0 || v.actions.LoadThread == nil {
			return
		}
		v.actions.LoadThread(ctx, keys, func(k Key, m *mc.Message, err error) {
			if ctx.Err() == nil {
				next := maps.Clone(bodies.Peek())
				next[k] = threadBody{message: m, err: err}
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
		kept := make(map[Key]threadBody)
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
	expansion := ui.NewSignal(0)
	ui.Row().Label("线程标题栏").Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(func() string {
			if rows := group.Get(); len(rows) != 0 {
				return title(rows[0].Subject)
			}
			return ""
		}).Style(v.heading(), grow).Selectable()
		ui.Button("全部展开").Style(flat, v.muted()).OnClick(func() {
			expansion.Set(absExpansion(expansion.Peek()) + 1)
		})
		ui.Button("全部收起").Style(flat, v.muted()).OnClick(func() {
			expansion.Set(-absExpansion(expansion.Peek()) - 1)
		})
	})
	ui.ScrollView().Label("线程邮件").TrackScroll(scroll).Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(0), s.PaddingRight(mailScrollbarGutter)).Children(func() {
			ui.ForStore(group.Get, func(r Row) Key { return r.Key }, func(row *ui.Store[Row]) {
				k := row.Peek().Key
				body := ui.NewMemo(func() threadBody {
					if v.state.Chosen.Get() == k {
						if m := v.state.Message.Get(); m != nil && folder.Get().Key(m.Summary) == k {
							return threadBody{message: m}
						}
					}
					return bodies.Get()[k]
				})
				v.threadCard(size, folder, row, body, jump, expansion, func() {
					next := maps.Clone(bodies.Peek())
					delete(next, k)
					bodies.Set(next)
					load(scope, []Key{k})
				})
			})
		})
	})
}

func absExpansion(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (v *View) threadCard(size ui.Reader[ui.Size], folder *ui.Memo[*Mailbox], row *ui.Store[Row], body *ui.Memo[threadBody], jump *ui.Signal[*Key], expansion *ui.Signal[int], retry func()) {
	k := row.Peek().Key
	open := ui.NewSignal(v.state.Chosen.Peek() == k)
	ui.Watch(v.state.Chosen.Get, func(current, previous Key) {
		if current == k && previous != current {
			open.Set(true)
		}
	})
	var header ui.Element
	ui.Watch(expansion.Get, func(value, previous int) {
		if value != previous {
			open.Set(value > 0)
		}
	})
	ui.Column().Style(wide, s.MinWidth(0)).Children(func() {
		ui.Divider()
		ui.Column().Group().Style(wide, s.Gap(0)).Children(func() {
			ui.Row().Style(wide, s.Align(s.Center), s.Gap(4), s.GroupHover(s.Background(s.Palette.SurfaceHover)), s.GroupPressed(s.Background(s.Palette.SurfacePressed)),
				s.When(func() bool { return v.state.Chosen.Get() == k }, s.Background(s.Palette.Accent.Alpha(.07))), s.Radius(6)).
				ContextMenu(func(menu *ui.Menu) {
					if !v.state.Locked.Peek() {
						v.messageMenuItems(menu, folder.Peek(), row.Peek().Summary)
					}
				}).Children(func() {
				ui.ButtonBase().Ref(&header).Style(flat, grow, s.Padding(10), s.Gap(9), s.MinHeight(func() float32 { return 20 + 44*TextSizeScale(v.state.TextSize.Get()) }),
					s.Pressed(), s.Hover()).
					Label(func() string {
						if open.Get() {
							return "收起邮件 " + title(row.Get().Subject)
						}
						return "展开邮件 " + title(row.Get().Subject)
					}).Disabled(v.state.Locked).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
					ui.Icon(func() *ui.SVG {
						if open.Get() {
							return expandedIcon
						}
						return collapsedIcon
					}).Style(v.muted())
					readerAvatar(func() string { return sender(row.Get().From) })
					ui.Column().Style(grow, s.Gap(3)).Children(func() {
						ui.Text(func() string { return sender(row.Get().From) }).Style(wide, s.MaxLines(1), v.font(15), s.FontWeight(s.Bold))
						ui.Show(func() bool { return !open.Get() }, func() {
							ui.Text(func() string {
								r := row.Get()
								if r.Preview != "" {
									return r.Preview
								}
								return title(r.Subject)
							}).Style(v.muted(), line)
						})
					})
					ui.Text(func() string { return row.Get().Date.Local().Format("2006-01-02 15:04") }).Style(v.muted())
				})
				ui.Dynamic(func() { v.messageMenu(folder.Get(), row.Get().Summary) })
			})
		})
		ui.Show(open.Get, func() {
			ui.Column().Style(wide, s.Padding(12, 10), s.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					r := row.Get().Summary
					b, content := folder.Get(), body.Get()
					v.recipients(r)
					switch {
					case content.message != nil:
						v.messageContent(k, content.message)
						v.responseActions(size, b, r, content.message)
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
