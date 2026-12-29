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

func (v *View) threadHeaderHeight() float32 {
	return 20 + 54*TextSizeScale(v.state.TextSize.Get())
}

func (v *View) threadReader(size ui.Reader[ui.Size], group *ui.Memo[[]Row], jump *ui.Signal[*Key]) {
	rows := ui.NewMemoFunc(func() []Row { return chronological(group.Get()) }, nil)
	folder := ui.NewMemoFunc(v.state.Box.Get, func(a, b *Mailbox) bool {
		return a.Account.ID == b.Account.ID && a.Folder == b.Folder && slices.Equal(a.Folders, b.Folders)
	})
	saved := v.state.Resume
	if saved != nil && saved.Selected != v.state.Chosen.Peek() {
		saved = nil
	}
	initial := map[Key]bool{}
	if saved != nil {
		v.state.Resume = nil
		for _, card := range saved.Cards {
			initial[card.Key] = card.Open
		}
	}
	expanded := ui.NewSet[Key]()
	ui.WatchFunc(func() []CardState {
		var states []CardState
		for _, r := range rows.Get() {
			states = append(states, CardState{Key: r.Key, Open: expanded.Has(r.Key)})
		}
		return states
	}, func(states, _ []CardState) { v.state.OpenCards.Set(states) }, slices.Equal[[]CardState])
	bodies := ui.NewSignalFunc(map[Key]threadBody{}, nil)
	var cancel context.CancelFunc
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	load := func(loader ThreadLoader, ctx context.Context, keys []Key) {
		if len(keys) == 0 || loader == nil {
			return
		}
		loader(ctx, keys, func(k Key, m *mc.Message, err error) {
			if ctx.Err() == nil {
				next := maps.Clone(bodies.Peek())
				next[k] = threadBody{message: m, err: err}
				bodies.Set(next)
			}
		})
	}
	localOnly := saved != nil
	var scope context.Context
	ui.WatchFunc(func() []Key {
		if rows := group.Get(); len(rows) > 0 {
			return rows[0].Members
		}
		return nil
	}, func(current, _ []Key) {
		if cancel != nil {
			cancel()
		}
		scope, cancel = context.WithCancel(context.Background())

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
		loader := v.actions.LoadThread
		if localOnly {
			loader = v.actions.LoadCachedThread
			localOnly = false
		}
		load(loader, scope, missing)
	}, slices.Equal[[]Key])
	expansion := ui.NewSignal(0)
	expand := func(open bool) {
		next := absExpansion(expansion.Peek()) + 1
		if !open {
			next = -next
		}
		expansion.Set(next)
	}
	v.conversationToolbar(rows.Get, expand, func(k Key) *mc.Message { return bodies.Get()[k].message })
	ui.Divider()
	ui.Row().Label("线程标题栏").Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(func() string {
			if rows := group.Get(); len(rows) != 0 {
				return title(rows[0].Subject)
			}
			return ""
		}).Style(v.heading(), grow).Selectable()
	})
	scroll := ui.NewScrollState()
	ui.Watch(func() Position {
		items := rows.Get()
		if len(items) == 0 {
			return Position{}
		}
		return Position{Key: items[0].Key, Offset: scroll.Y()}
	}, func(p, _ Position) {
		if saved != nil && saved.Body.Key == p.Key && p.Key.UID != 0 {
			p.Offset = max(0, saved.Body.Offset)
			scroll.ScrollTo(0, p.Offset)
			saved = nil
		}
		v.state.BodyPosition.Set(p)
	})
	pane := ui.ScrollView().TrackScroll(scroll).Label("线程邮件").Style(wide, grow)
	reading := &threadViewport{pane: pane, bodies: make(map[Key]ui.Element)}
	pane.OnScroll(func(e ui.ScrollEvent) bool {
		if e.DY != 0 && e.Mods == 0 {
			reading.user = true
		}
		return false
	})
	ui.Watch(v.state.Chosen.Get, func(_, _ Key) {
		reading.user = false
		reading.started = false
	})
	ui.Watch(scroll.Y, func(y, old float32) {
		if reading.user && y != old {
			reading.started = true
			reading.check(v, y-old)
		}
	})
	pane.Children(func() {
		// A late target needs room below it even before its body arrives.
		// Reserve that room at the end of a long conversation, never between messages.
		minHeight := func() float32 {
			if expansion.Get() < 0 {
				return 0
			}
			items := rows.Get()
			pane := size.Get().Height
			step := v.threadHeaderHeight() + 1 // divider
			if float32(len(items))*step <= pane {
				return 0
			}
			selected := v.state.Chosen.Get()
			for i, item := range items {
				if item.Key == selected {
					return float32(i)*step + pane
				}
			}
			return 0
		}
		ui.Column().Style(wide, s.Gap(0), s.PaddingRight(mailScrollbarGutter), s.MinHeight(minHeight)).Children(func() {
			ui.ForStore(rows.Get, func(r Row) Key { return r.Key }, func(row *ui.Store[Row]) {
				k := row.Peek().Key
				body := ui.NewMemo(func() threadBody {
					if v.state.Chosen.Get() == k {
						if m := v.state.Message.Get(); m != nil && folder.Get().Key(m.Summary) == k {
							return threadBody{message: m}
						}
					}
					return bodies.Get()[k]
				})
				remember := func() {
					current := group.Peek()
					if len(current) > 0 {
						v.threadResume[threadKey(current)] = k
					}
				}
				v.threadCard(reading, folder, row, body, jump, expansion, initial, expanded, remember, func() {
					next := maps.Clone(bodies.Peek())
					delete(next, k)
					bodies.Set(next)
					load(v.actions.LoadThread, scope, []Key{k})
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

func (v *View) threadCard(reading *threadViewport, folder *ui.Memo[*Mailbox], row *ui.Store[Row], body *ui.Memo[threadBody], jump *ui.Signal[*Key], expansion *ui.Signal[int], initial map[Key]bool, expanded *ui.Set[Key], remember, retry func()) {
	k := row.Peek().Key
	value, restored := initial[k]
	delete(initial, k)
	open := ui.NewSignal(value || !restored && (v.state.Chosen.Peek() == k || !row.Peek().Seen))
	reported := row.Peek().Seen
	ui.Watch(func() bool { return row.Get().Seen }, func(seen, _ bool) {
		if seen {
			reported = true
			delete(reading.bodies, k)
		}
	})
	ui.Watch(open.Get, func(value, _ bool) { expanded.Set(k, value) })

	details := ui.NewSignal(false)
	var header ui.Element
	ui.Watch(expansion.Get, func(value, previous int) {
		if value != previous {
			open.Set(value > 0)
			if value < 0 {
				details.Set(false)
				if v.state.Chosen.Peek() == k {
					header.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
				}
			}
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
				ui.ButtonBase().Ref(&header).Style(flat, grow, s.Padding(10), s.Gap(9), s.Height(v.threadHeaderHeight),
					s.Pressed(), s.Hover()).
					Label(func() string {
						if open.Get() {
							return "收起邮件 " + title(row.Get().Subject)
						}
						return "展开邮件 " + title(row.Get().Subject)
					}).Disabled(v.state.Locked).OnClick(func() {
					open.Set(!open.Peek())
					if open.Peek() {
						remember()
						v.state.Chosen.Set(k)
					} else {
						details.Set(false)
					}
				}).Children(func() {
					ui.Icon(func() *ui.SVG {
						if open.Get() {
							return expandedIcon
						}
						return collapsedIcon
					}).Style(v.muted())
					ui.Dynamic(func() { v.headerContent(row.Get().Summary, details, open) })
				})
				ui.Dynamic(func() { v.messageMenu(folder.Get(), row.Get().Summary) })
			})
		})
		ui.Show(open.Get, func() {
			ui.Column().Style(wide, s.Padding(12, 10), s.Gap(14)).Children(func() {
				ui.Dynamic(func() { v.messageDetails(row.Get().Summary, details) })
				ui.Divider()
				// The normal read and background thread load can supply the same
				// immutable message. Keep its WebView mounted when the second copy arrives.
				ui.DynamicOnFunc(body.Get, func(content threadBody) {
					switch {
					case content.message != nil:
						area := ui.Column().Style(wide, s.Gap(14))
						if !reported {
							reading.bodies[k] = area
							ui.OnCleanup(func() { delete(reading.bodies, k) })
							if reading.started {
								reading.check(v, 0)
							}
						}
						area.Children(func() { v.messageContent(k, content.message) })
					case content.err != nil:
						ui.Text("无法读取正文").Style(v.muted()).Tooltip(content.err.Error())
						ui.Button("重试读取").Disabled(v.state.Locked).OnClick(retry)
					default:
						v.bodyLoadingNotice()
					}
				}, func(a, b threadBody) bool { return a.message != nil && b.message != nil || a == b })
			})
		})
	})
	// The selected card is open on its first layout. ScrollIntoView queues
	// positioning for that same layout, including a newly mounted thread.
	reveal := func() {
		open.Set(true)
		remember()
		header.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
	}
	ui.Watch(v.state.Chosen.Get, func(selected, _ Key) {
		if restored {
			restored = false
			return
		}
		if selected == k {
			reveal()
		}
	})
	ui.Watch(jump.Get, func(target, _ *Key) {
		if target != nil && *target == k && v.state.Chosen.Peek() == k {
			reveal()
		}
	})
}

type threadViewport struct {
	pane          ui.Element
	user, started bool
	bodies        map[Key]ui.Element
}

// Bounds reflect the completed layout. Ignore automatic positioning and
// consider both the visible portion and bodies crossed in one large step.
func (p *threadViewport) check(v *View, delta float32) {
	if v.actions.ThreadSeen == nil {
		return
	}
	ui.Current().Post(func() {
		if !p.started || !p.pane.Valid() || v.state.Locked.Peek() {
			return
		}
		view := p.pane.Bounds()
		for k, el := range p.bodies {
			if k == v.state.Chosen.Peek() || !el.Valid() {
				continue
			}
			r := el.Bounds()
			top, bottom := r.Y-view.Y, r.Y-view.Y+r.H
			visible := min(bottom, view.H) - max(top, 0)
			crossed := bottom <= 0 && bottom+delta > 0 || top >= view.H && top+delta < view.H
			if r.H > 0 && (visible >= min(24, r.H) || crossed) {
				delete(p.bodies, k)
				v.actions.ThreadSeen(k)
			}
		}
	})
}
