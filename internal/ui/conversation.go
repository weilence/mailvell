package ui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Only the toolbar and subject participate in native layout. The fallback
// remains usable when the platform cannot start its web engine.
func (v *View) reader(groups *ui.Memo[[][]Row], jump *ui.Signal[*Key]) {
	if v.actions.NewReaderView == nil {
		v.fallbackReader(groups, jump)
		return
	}
	rows := v.conversationRows(groups)
	ui.Show(func() bool { return len(v.state.Config.Get().Accounts) > 0 }, func() {
		ui.DynamicOn(func() mc.ImageProxySettings { return v.state.Config.Get().EffectiveImageProxy() }, func(proxy mc.ImageProxySettings) {
			failed := ui.NewSignal(false)
			ui.Show(failed.Get, func() { v.fallbackReader(groups, jump) }, func() {
				web, err := v.actions.NewReaderView(proxy)
				if err != nil || web == nil {
					v.fallbackReader(groups, jump)
					return
				}
				c := newConversation(v)
				pane := ui.Column().Style(full, s.PaddingX(18), s.PaddingY(12), s.Gap(10))
				pane.Children(func() {
					ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
						v.conversationHeader(pane.Size(), rows, c)
					}, v.emptyReader)
					c.mount(web, func() { failed.Set(true) })
					c.watch(rows, jump)
				})
			})
		})
	}, func() { v.fallbackReader(groups, jump) })
}

func (v *View) conversationHeader(size ui.Reader[ui.Size], rows *ui.Memo[[]Row], c *conversation) {
	ui.Dynamic(func() {
		b, k, m := v.state.Box.Get(), v.state.Chosen.Get(), v.state.Message.Get()
		if m != nil && b.Key(m.Summary) != k {
			m = nil
		}
		for _, r := range rows.Get() {
			if r.Key == k {
				v.conversationToolbar(size, b, r.Summary, m)
				break
			}
		}
	})
	ui.Divider()
	ui.Row().Label("邮件标题栏").Style(wide, s.Align(s.Center), s.Gap(6)).Children(func() {
		subject := func() string {
			if items := rows.Get(); len(items) > 0 {
				return title(items[0].Subject)
			}
			return ""
		}
		ui.Text(subject).Label("邮件主题").Style(v.heading(), grow, s.MaxLines(2)).Tooltip(subject).Selectable()
		ui.Show(func() bool { return len(rows.Get()) > 1 }, func() {
			ui.Button("全部展开").Style(flat, v.muted()).OnClick(func() { c.expandAll(true) })
			ui.Button("全部收起").Style(flat, v.muted()).OnClick(func() { c.expandAll(false) })
		})
	})
}

func (v *View) conversationToolbar(size ui.Reader[ui.Size], b *Mailbox, r mc.Summary, m *mc.Message) {
	k := b.Key(r)
	respond := func(mode string) {
		if m != nil && v.actions.Respond != nil {
			v.actions.Respond(k, m, mode)
		}
	}
	ui.Row().Label("邮件操作栏").Style(wide, s.Align(s.Center), s.Gap(4)).Disabled(v.state.Locked).Children(func() {
		for _, op := range []struct{ icon, label, role string }{{"归档", "归档邮件", "archive"}, {"已删除", "移至废纸篓", "trash"}} {
			iconAction(folderIcons[op.icon], op.label).OnClick(func() {
				if v.actions.Move != nil {
					v.actions.Move(k, "", op.role)
				}
			})
		}
		ui.MenuButton("移动到", func(menu *ui.Menu) { v.moveMenu(menu, b, k) }).Style(flat).Disabled(!canMove(b))
		ui.Row().Style(grow)
		ui.Button("回复").Style(flat, s.Background(s.Palette.Accent.Alpha(.1))).Disabled(m == nil).OnClick(func() { respond("回复") })
		ui.DynamicOn(func() bool { return size.Get().Width < 560*TextSizeScale(v.state.TextSize.Get()) }, func(compact bool) {
			modes := []string{"全部回复", "转发"}
			if !compact {
				for _, mode := range modes {
					ui.Button(mode).Style(flat).Disabled(m == nil).OnClick(func() { respond(mode) })
				}
			}
			ui.MenuButton("…", func(menu *ui.Menu) {
				if compact {
					for _, mode := range modes {
						menu.Item(mode).Disabled(m == nil).OnClick(func() { respond(mode) })
					}
				}
				if act := v.listReply(b, r, m); act != nil {
					menu.Item("回复至邮件列表").OnClick(act)
				}
				menu.Item(markLabel(r.Seen)).OnClick(func() {
					if v.actions.SetSeen != nil {
						v.actions.SetSeen(k, !r.Seen)
					}
				})
				if v.actions.CopyMIME != nil {
					menu.Item("复制原始 MIME").OnClick(func() { v.actions.CopyMIME(k) })
				}
			}).Style(flat).Label("更多操作").Tooltip("更多操作")
		})
	})
}

func (v *View) conversationRows(groups *ui.Memo[[][]Row]) *ui.Memo[[]Row] {
	return ui.NewMemoFunc(func() []Row {
		b, k := v.state.Box.Get(), v.state.Chosen.Get()
		if g := threadFor(groups.Get(), k); len(g) > 1 {
			return chronological(g)
		}
		r, ok := ResolveSelection(b, v.state.Search.Get(), v.state.Picked.Get(), v.state.Message.Get(), k)
		if !ok {
			return nil
		}
		return []Row{{Key: k, Summary: r}}
	}, func(a, b []Row) bool {
		return slices.EqualFunc(a, b, func(x, y Row) bool { return x.Key == y.Key && x.Summary == y.Summary })
	})
}

type cardState struct {
	row                                   Row
	id                                    int
	open, granted, loading, failed, plain bool
	message                               *mc.Message
}

type conversation struct {
	view          *View
	ctx           context.Context
	cancel        context.CancelFunc
	cards         []*cardState
	selected      Key
	nextID, focus int
	// A pointer selection inside a card changes the toolbar target without
	// jumping the document to the beginning of that card.
	local   Key
	send    func(readerSnapshot)
	openURL func(string)
	links   map[int][]string
}

func newConversation(v *View) *conversation {
	return &conversation{view: v, links: make(map[int][]string)}
}

func (c *conversation) find(k Key) *cardState {
	for _, card := range c.cards {
		if card.row.Key == k {
			return card
		}
	}
	return nil
}

func (c *conversation) watch(rows *ui.Memo[[]Row], jump *ui.Signal[*Key]) {
	v := c.view
	ui.OnCleanup(func() {
		if c.cancel != nil {
			c.cancel()
		}
	})
	type input struct {
		items                 []Row
		chosen                Key
		jump                  *Key
		message               *mc.Message
		cfg                   *mc.Config
		reading, locked, dark bool
		size                  string
	}
	host := ui.Current()
	ui.WatchFunc(func() input {
		return input{
			items: rows.Get(), chosen: v.state.Chosen.Get(), jump: jump.Get(),
			message: v.state.Message.Get(), cfg: v.state.Config.Get(),
			reading: v.state.StatusKind.Get() == StatusReading, locked: v.state.Locked.Get(),
			dark: host.Theme().Dark, size: v.state.TextSize.Get(),
		}
	}, func(in, prev input) {
		if len(in.items) == 0 {
			if c.cancel != nil {
				c.cancel()
				c.ctx, c.cancel = nil, nil
				c.cards = nil
				c.selected, c.local = Key{}, Key{}
				clear(c.links)
				c.send(readerSnapshot{})
			}
			return
		}
		c.reconcile(in.items, in.chosen, in.jump != nil && in.jump != prev.jump && *in.jump == in.chosen)
		if m := in.message; m != nil && v.state.Box.Peek().Key(m.Summary) == in.chosen {
			if card := c.find(in.chosen); card != nil {
				card.message = m
				card.failed = false
			}
		}
		c.publish()
	}, nil)
}

func (c *conversation) reconcile(rows []Row, chosen Key, jump bool) {
	old := make(map[Key]*cardState, len(c.cards))
	for _, card := range c.cards {
		old[card.row.Key] = card
	}
	if c.ctx == nil || old[chosen] == nil && !slices.ContainsFunc(rows, func(r Row) bool { return r.Key == c.selected }) {
		if c.cancel != nil {
			c.cancel()
		}
		c.ctx, c.cancel = context.WithCancel(context.Background())
		clear(old)
		clear(c.links)
	}
	c.cards = make([]*cardState, 0, len(rows))
	for _, r := range rows {
		card := old[r.Key]
		if card == nil {
			c.nextID++
			card = &cardState{id: c.nextID, open: !r.Seen || r.Key == chosen}
		}
		card.row = r
		c.cards = append(c.cards, card)
	}
	if len(rows) == 1 {
		c.cards[0].open = true
	}
	if chosen != c.selected || jump {
		if card := c.find(chosen); card != nil {
			if c.local != chosen || jump {
				card.open = true
				c.focus++
			}
			if len(rows) > 1 {
				c.view.threadResume[threadKey(rows)] = chosen
			}
		}
		c.selected = chosen
		c.local = Key{}
	}
}

func (c *conversation) expandAll(open bool) {
	for _, card := range c.cards {
		card.open = open
	}
	c.publish()
}

func (c *conversation) publish() {
	v := c.view
	host := ui.Current()
	cfg := v.state.Config.Peek()
	snap := readerSnapshot{
		Thread: c.cards[0].id, Focus: c.focus, Locked: v.state.Locked.Peek(),
		Scale: TextSizeScale(v.state.TextSize.Peek()), Dark: host.Theme().Dark,
	}
	invalid := cfg.EffectiveImageProxy().Validate() != nil
	var missing []Key
	for _, card := range c.cards {
		r := card.row
		selected := r.Key == c.selected
		if selected {
			snap.Selected = card.id
		}
		if card.open && card.message == nil && !card.loading && !card.failed && !selected && v.actions.LoadThread != nil {
			card.loading = true
			missing = append(missing, r.Key)
		}
		allow := card.granted || cfg.AllowsRemoteImages(r.Key.Box, r.From) || card.message != nil && card.message.RemoteImagesAllowed
		item := readerItem{
			ID: card.id, Plain: card.plain, Open: card.open, Row: r.Summary,
			Invalid: invalid && allow, Allow: allow && !invalid,
			Retry: card.failed || selected && card.message == nil && !card.loading && v.state.StatusKind.Peek() != StatusReading,
		}
		if card.open {
			item.Message = card.message
		}
		snap.Items = append(snap.Items, item)
	}
	c.send(snap)
	if len(missing) > 0 {
		ctx := c.ctx
		v.actions.LoadThread(ctx, missing, func(k Key, m *mc.Message, err error) {
			if ctx.Err() != nil {
				return
			}
			card := c.find(k)
			if card == nil {
				return
			}
			card.loading = false
			if card.message == nil {
				card.failed = err != nil || m == nil || v.state.Box.Peek().Key(m.Summary) != k
				if !card.failed {
					card.message = m
				}
			}
			c.publish()
		})
	}
}

// The page sends only transient numeric IDs and a fixed command vocabulary.
// Destinations, files, account identity and message keys stay in Go.
func (c *conversation) command(text string) {
	fields := strings.Split(text, ":")
	if len(fields) != 4 || fields[0] != "mailvell" {
		return
	}
	id, e := strconv.Atoi(fields[1])
	n, err := strconv.Atoi(fields[3])
	if err != nil || e != nil || n < 0 {
		return
	}
	v := c.view
	if v.state.Locked.Peek() || v.state.Chosen.Peek() != c.selected {
		return
	}
	for _, card := range c.cards {
		if card.id != id {
			continue
		}
		k, m := card.row.Key, card.message
		if fields[2] == "toggle" || fields[2] == "select" {
			if fields[2] == "toggle" && len(c.cards) > 1 {
				card.open = !card.open
			}
			if card.open && k != c.selected {
				c.local = k
				v.state.Chosen.Set(k)
				return
			}
			if fields[2] == "toggle" {
				c.publish()
			}
			return
		}
		if !card.open {
			return
		}
		if fields[2] == "retry" && m == nil {
			card.failed = false
			if k == c.selected && v.actions.Read != nil {
				v.actions.Read(k)
			}
			c.publish()
			return
		}
		if m == nil {
			return
		}
		switch fields[2] {
		case "plain":
			card.plain = true
			c.publish()
		case "save":
			if n < len(m.Attachments) && v.actions.SaveAttachment != nil {
				v.actions.SaveAttachment(m.Attachments[n])
			}
		case "respond":
			modes := []string{"回复", "全部回复", "转发", "回复至邮件列表"}
			if n < len(modes) && (n != 3 || card.row.Headers.ListPostAddress() != "") && v.actions.Respond != nil {
				v.actions.Respond(k, m, modes[n])
			}
		case "images":
			if !card.granted && v.actions.GrantImages != nil {
				v.actions.GrantImages(k)
			}
			card.granted = true
			c.publish()
		case "sender":
			if v.actions.SetImageSender != nil && mc.ImageSenderAddress(card.row.From) != "" {
				v.actions.SetImageSender(k.Box, card.row.From, true)
			}
		case "link":
			if links := c.links[id]; n < len(links) && links[n] != "" {
				c.openURL(links[n])
			}
		}
		return
	}
}
