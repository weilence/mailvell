package ui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) reader(groups *ui.Memo[[][]Row], jump *ui.Signal[*Key]) {
	rows := v.conversationRows(groups)
	ui.Show(func() bool { return len(v.state.Config.Get().Accounts) > 0 }, func() {
		c := newConversation(v)
		c.pane(rows, jump, c.surface)
	}, v.emptyReader)
}

func (c *conversation) pane(rows *ui.Memo[[]Row], jump *ui.Signal[*Key], mount func()) {
	v := c.view
	// Keep the native surface at its final size even between folders.
	// Cover both title and content until the same page is ready.
	covered := func() bool { return c.displayedSubject.Get() == "" && !c.unavailable.Get() }
	ui.Column().Style(mailPane).Children(func() {
		ui.Column().Style(full, s.PaddingX(18), s.PaddingY(12), s.Gap(10)).IgnoreInput(covered).AccessHidden(covered).Children(func() {
			v.conversationHeader(rows, c)
			if v.actions.RespondInline != nil {
				c.readAndReply(rows, mount)
			} else {
				mount()
			}
			c.watch(rows, jump)
		})
		ui.Show(covered, func() {
			ui.Column().Style(full, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Background(mailPaper)).Children(v.emptyReader)
		})
	})
}

func (v *View) conversationHeader(rows *ui.Memo[[]Row], c *conversation) {
	v.conversationToolbar(rows.Get, c.expandAll, nil)
	ui.Divider().Style(wide, s.Background(mailLine))
	ui.Row().Label("邮件标题栏").Style(wide, s.Align(s.Center), s.Gap(6)).Children(func() {
		subject := func() string {
			if text := c.displayedSubject.Get(); text != "" {
				return text
			}
			return "\u3000" // Reserve the title line under the empty-state cover.
		}
		ui.Text(subject).Label("邮件主题").Style(v.heading(), v.font(22), grow, s.LineHeight(1.5), s.MaxLines(1)).Tooltip(subject).Selectable()
		ui.Show(func() bool { return len(rows.Get()) > 1 }, func() {
			target := ui.NewMemo(func() mail.Summary {
				k := v.state.Chosen.Get()
				for _, row := range rows.Get() {
					if row.Key == k {
						return row.Summary
					}
				}
				return mail.Summary{}
			})
			ui.ButtonBase().Label("返回当前邮件").Tooltip(func() string { return "定位到当前邮件 · " + target.Get().From }).
				Style(flat, s.Background(mailGroup), s.Radius(15), s.Padding(5, 9), s.Gap(6), s.Hover(s.Background(mailHover))).
				OnClick(c.locateCurrent).Children(func() {
				ui.Text(func() string { return strconv.Itoa(len(rows.Get())) + " 封邮件" }).Style(v.muted(), v.font(12))
				ui.Text(func() string { return sender(target.Get().From) }).Style(v.font(12), s.MaxWidth(82), s.MaxLines(1))
			})
		})
	})
}

var (
	replyAllIcon    = glyph("M7 5 L1.5 11 7 17 M14 5 L8 11 14 17 V13 Q20 13 22 19 Q22 9 14 9 Z")
	forwardIcon     = glyph("M14 5 L21 11 14 17 V13 Q6 13 3 19 Q3 9 14 9 Z")
	listReplyIcon   = glyph("M9 3 L4 8 9 13 M4 8 H15 Q20 8 20 13 M4 17 H20 M4 21 H16")
	moveMailIcon    = glyph("M3 17 V6 Q3 4 5 4 H10 L12 7 H19 Q21 7 21 9 V18 Q21 20 19 20 H15 M2 15 H13 M9 11 L13 15 9 19")
	markUnreadIcon  = glyph("M3 5 H21 V19 H3 Z M3 6 L12 13 21 6")
	markReadIcon    = glyph("M3 9 L12 3 21 9 V21 H3 Z M3 9 L12 15 21 9 M3 21 L10 14 M21 21 L14 14")
	expandAllIcon   = glyph("M7 8 L12 3 17 8 M4 12 H20 M7 16 L12 21 17 16")
	collapseAllIcon = glyph("M7 3 L12 8 17 3 M4 12 H20 M7 21 L12 16 17 21")
	copySourceIcon  = glyph("M8 6 V3 H20 V17 H17 M4 7 H16 V21 H4 Z M7 12 H13 M7 16 H11")
)

type toolbarTarget struct {
	key                         Key
	message                     *mail.Message
	seen, list, thread, reading bool
}

// Keep the native controls mounted. Bind only the properties that change,
// and resolve the current target at activation, never at construction.
func (v *View) conversationToolbar(rows func() []Row, expand func(bool), cached func(Key) *mail.Message) {
	current := ui.NewMemo(func() toolbarTarget {
		k, b := v.state.Chosen.Get(), v.state.Box.Get()
		items := rows()
		for _, r := range items {
			if r.Key != k {
				continue
			}
			m := v.state.Message.Get()
			if m == nil || b.Key(m.Summary) != k {
				m = nil
				if cached != nil {
					m = cached(k)
				}
			}
			return toolbarTarget{key: k, message: m, seen: r.Seen, list: r.Headers.ListPostAddress() != "", thread: len(items) > 1, reading: v.state.StatusKind.Get() == StatusReading}
		}
		return toolbarTarget{}
	})

	// A click during a read belongs only to that selection. Never reuse the
	// previous body, nor open a composer after cancellation or a failed read.
	var pending Key
	var mode string
	ui.Watch(current.Get, func(t, _ toolbarTarget) {
		if mode == "" {
			return
		}
		if t.key == pending && t.reading && t.message == nil && !v.state.Locked.Peek() {
			return
		}
		action := mode
		mode = ""
		if t.key == pending && t.message != nil && !v.state.Locked.Peek() && (action != "回复至邮件列表" || t.list) {
			v.actions.Respond(t.key, t.message, action)
		}
	})
	disabled := func() bool {
		t := current.Get()
		return v.actions.Respond == nil || (t.message == nil && !t.reading)
	}
	ui.Toolbar(func() {
		respond := func(icon *ui.SVG, action string) ui.Element {
			return iconAction(icon, action).Tooltip(action).Disabled(disabled).OnClick(func() {
				t := current.Peek()
				if t.message != nil {
					v.actions.Respond(t.key, t.message, action)
				} else if t.reading {
					pending, mode = t.key, action
				}
			})
		}
		respond(replyIcon, "回复")
		respond(replyAllIcon, "全部回复")
		respond(forwardIcon, "转发")

		move := func(role string) func() {
			return func() {
				if v.actions.Move != nil {
					v.actions.Move(current.Peek().key, "", role)
				}
			}
		}
		iconAction(folderIcons["归档"], "归档邮件").Style(s.MarginLeft(8)).OnClick(move("archive"))
		iconAction(folderIcons["已删除"], "移至废纸篓").OnClick(move("trash"))
		iconAction(moveMailIcon, "移动到").Disabled(func() bool { return !canMove(v.state.Box.Get()) }).Menu(func(menu *ui.Menu) {
			v.moveMenu(menu, v.state.Box.Peek(), current.Peek().key)
		})
		label := func() string { return markLabel(current.Get().seen) }
		ui.Button("").Label(label).Tooltip(label).Style(iconButton).OnClick(func() {
			t := current.Peek()
			if v.actions.SetSeen != nil {
				v.actions.SetSeen(t.key, !t.seen)
			}
		}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if current.Get().seen {
					return markUnreadIcon
				}
				return markReadIcon
			}).Style(s.FontSize(18))
		})

		if expand != nil {
			ui.Show(func() bool { return current.Get().thread }, func() {
				iconAction(expandAllIcon, "全部展开").Disabled(func() bool {
					return !slices.ContainsFunc(v.state.OpenCards.Get(), func(card CardState) bool { return !card.Open })
				}).Style(s.MarginLeft(8)).OnClick(func() { expand(true) })
				iconAction(collapseAllIcon, "全部收起").Disabled(func() bool {
					return !slices.ContainsFunc(v.state.OpenCards.Get(), func(card CardState) bool { return card.Open })
				}).OnClick(func() { expand(false) })
			})
		}
		ui.Show(func() bool { return current.Get().list }, func() {
			respond(listReplyIcon, "回复至邮件列表").Style(s.MarginLeft(8))
		})
		if v.actions.CopyMIME != nil {
			iconAction(copySourceIcon, "复制原始 MIME").Style(s.MarginLeft(8)).Tooltip("复制原始 MIME（含邮件头、正文和附件）").OnClick(func() { v.actions.CopyMIME(current.Peek().key) })
		}
	}).Label("邮件操作栏").Style(wide, s.Padding(0), s.Gap(4)).Disabled(func() bool { return v.state.Locked.Get() || current.Get().key.UID == 0 })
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
	readReported                          bool
	message                               *mail.Message
}

type conversation struct {
	resume           *readerAnchor
	displayedSubject *ui.Signal[string]
	unavailable      *ui.Signal[bool]
	view             *View
	ctx              context.Context
	cancel           context.CancelFunc
	cards            []*cardState
	selected         Key
	nextID, focus    int
	// A pointer selection inside a card changes the toolbar target without
	// jumping the document to the beginning of that card.
	local        Key
	send         func(readerSnapshot)
	openURL      func(string)
	allowTracker func(int, int)
	trackerFor   func(int, int) (mailhtml.Tracker, bool)
	retryImages  func(int)
	links        map[int][]string
	embedded     map[int]map[string]bool
}

func newConversation(v *View) *conversation {
	return &conversation{view: v, links: make(map[int][]string), embedded: make(map[int]map[string]bool), displayedSubject: ui.NewSignal(""), unavailable: ui.NewSignal(false)}
}

// The native subject follows the displayed page. A delayed acknowledgment
// for a discarded page must not change it or re-enable input.
func (c *conversation) showSubject(thread int) bool {
	if len(c.cards) == 0 || c.cards[0].id != thread {
		return false
	}
	c.displayedSubject.Set(title(c.cards[0].row.Subject))
	return true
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
		message               *mail.Message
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
				clear(c.embedded)
				c.send(readerSnapshot{})
			}
			return
		}
		load := v.actions.LoadThread
		changed := in.chosen != c.selected
		c.reconcile(in.items, in.chosen, in.jump != nil && in.jump != prev.jump && *in.jump == in.chosen)
		if changed {
			c.resume = nil
			v.state.BodyPosition.Set(Position{})
			if saved := v.state.Resume; saved != nil && saved.Selected == in.chosen {
				v.state.Resume = nil
				load = v.actions.LoadCachedThread
				c.restore(saved)
			}
		}
		if m := in.message; m != nil && v.state.Box.Peek().Key(m.Summary) == in.chosen {
			if card := c.find(in.chosen); card != nil {
				// Retire the old page commands as well as the immediate grant.
				if old := card.message; old != nil && old != m && (old.BodyHash == "" || old.BodyHash != m.BodyHash) {
					delete(c.links, card.id)
					delete(c.embedded, card.id)
					c.nextID++
					card.id = c.nextID
					card.granted = false
				}
				card.message = m
				card.failed = false
			}
		}
		c.publishWith(load)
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
		clear(c.embedded)
	}
	c.cards = make([]*cardState, 0, len(rows))
	for _, r := range rows {
		card := old[r.Key]
		if card == nil {
			c.nextID++
			card = &cardState{id: c.nextID, open: !r.Seen || r.Key == chosen}
		}
		if card.row.Seen && !r.Seen {
			card.readReported = true
		} // Respect a manual mark-unread.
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

func (c *conversation) restore(saved *ReadingSession) {
	open := make(map[Key]bool, len(saved.Cards))
	for _, r := range saved.Cards {
		open[r.Key] = r.Open
	}
	for _, card := range c.cards {
		k := card.row.Key
		if value, ok := open[k]; ok && len(c.cards) > 1 {
			card.open = value
		}
		if k == saved.Body.Key {
			c.resume = &readerAnchor{ID: card.id, Offset: int(max(0, min(saved.Body.Offset, 1e7)))}
			c.view.state.BodyPosition.Set(saved.Body)
		}
		if k != c.selected && card.open && !card.row.Cached {
			card.failed = true
		}
	}
}

func (c *conversation) expandAll(open bool) {
	c.resume = nil
	c.view.state.BodyPosition.Set(Position{})
	if !open {
		// The old viewport may be deep inside a body that is about to
		// disappear. Re-anchor to the selected header after the DOM shrinks.
		c.focus++
	}
	for _, card := range c.cards {
		card.open = open
	}
	c.publish()
}

func (c *conversation) publish() { c.publishWith(c.view.actions.LoadThread) }

func (c *conversation) publishWith(load ThreadLoader) {
	v := c.view
	host := ui.Current()
	cfg := v.state.Config.Peek()
	snap := readerSnapshot{
		resume: c.resume,
		scope:  Key{Box: c.selected.Box, Folder: c.selected.Folder, Validity: c.selected.Validity},
		Thread: c.cards[0].id, Focus: c.focus, Locked: v.state.Locked.Peek(),
		Scale: TextSizeScale(v.state.TextSize.Peek()), Dark: host.Theme().Dark,
	}
	invalid := cfg.EffectiveImageProxy().Validate() != nil
	var missing []Key
	states := make([]CardState, 0, len(c.cards))
	for _, card := range c.cards {
		r := card.row
		states = append(states, CardState{Key: r.Key, Open: card.open})
		selected := r.Key == c.selected
		if selected {
			snap.Selected = card.id
		}
		if card.open && card.message == nil && !card.loading && !card.failed && !selected && load != nil {
			card.loading = true
			missing = append(missing, r.Key)
		}
		mode := cfg.ImageMode(r.Key.Box)
		allow := mode != mc.ImageStrict || card.granted || cfg.AllowsRemoteImages(r.Key.Box, r.From) || card.message != nil && card.message.RemoteImagesAllowed
		item := readerItem{
			ID: card.id, Plain: card.plain, Open: card.open, Row: r.Summary,
			ImageMode: mode, Invalid: invalid && allow, Allow: allow && !invalid,
			Retry: card.failed || selected && card.message == nil && !card.loading && v.state.StatusKind.Peek() != StatusReading,
		}
		if card.open {
			item.Message = card.message
			if !invalid {
				item.External = cfg.External[r.Key.Box]
			}
			if item.Allow {
				item.TrackerHosts = cfg.TrackerHosts(r.Key.Box, mc.ImageSenderAddress(r.From))
			}
		}
		snap.Items = append(snap.Items, item)
	}
	v.state.OpenCards.Set(states)
	c.send(snap)
	if len(missing) > 0 {
		ctx := c.ctx
		load(ctx, missing, func(k Key, m *mail.Message, err error) {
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
	if e == nil && (fields[2] == "save-selected" || fields[2] == "zip-selected") {
		c.saveSelected(id, fields[3], fields[2] == "zip-selected")
		return
	}
	n, err := strconv.Atoi(fields[3])
	if err != nil || e != nil || n < 0 {
		return
	}
	c.dispatch(id, fields[2], n)
}

func (c *conversation) dispatch(id int, action string, n int) {
	v := c.view
	if v.state.Locked.Peek() || v.state.Chosen.Peek() != c.selected {
		return
	}
	for _, card := range c.cards {
		if card.id != id {
			continue
		}
		k, m := card.row.Key, card.message
		if action == "position" {
			if n <= 10000000 {
				c.resume = nil
				v.state.BodyPosition.Set(Position{Key: k, Offset: float32(n)})
			}
			return
		}
		switch action {
		case "copy-from", "copy-to", "copy-cc":
			value := card.row.From
			if action == "copy-to" {
				value = card.row.To
			} else if action == "copy-cc" {
				value = card.row.Cc
			}
			if list := codec.AddressList(value); n < len(list) && list[n].Address != "" {
				ui.Current().Clipboard().SetText(list[n].Address)
			}
			return
		case "toggle":
			// Disclosure changes visibility only. A header click below also
			// makes the mail the target of the native toolbar.
			if len(c.cards) > 1 {
				card.open = !card.open
				c.publish()
			}
			return
		case "header", "select":
			if action == "header" {
				if len(c.cards) > 1 && k == c.selected {
					card.open = !card.open
					c.publish()
					return
				}
				card.open = true
			}
			if card.open && k != c.selected {
				c.local = k
				v.state.Chosen.Set(k)
			}
			return
		}
		if !card.open {
			return
		}
		if action == "viewed" {
			if n == c.focus && len(c.cards) > 1 && k != c.selected && m != nil && !card.row.Seen && !card.readReported && v.actions.ThreadSeen != nil {
				card.readReported = true
				v.actions.ThreadSeen(k)
			}
			return
		}
		if action == "retry" && m == nil {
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
		switch action {
		case "plain":
			card.plain = true
			c.publish()
		case "save":
			if n < len(m.Attachments) && !embeddedFile(m, m.Attachments[n], c.embedded[id]) && v.actions.SaveAttachment != nil {
				v.actions.SaveAttachment(m.Attachments[n])
			}
		case "saveall":
			var files []mail.Attachment
			for _, file := range m.Attachments {
				if !embeddedFile(m, file, c.embedded[id]) {
					files = append(files, file)
				}
			}
			if len(files) > 1 && v.actions.SaveAttachments != nil {
				v.actions.SaveAttachments(files)
			}
		case "retry-images":
			if c.retryImages != nil && !card.plain {
				c.retryImages(id)
			}
		case "tracker-source", "tracker-help":
			if c.trackerFor == nil || card.plain || n <= 0 {
				return
			}
			hit, ok := c.trackerFor(id, n)
			if !ok || hit.Sender == "" || hit.Sender != mc.ImageSenderAddress(card.row.From) {
				return
			}
			if action == "tracker-help" {
				if hit.Documentation != "" && c.openURL != nil {
					c.openURL(hit.Documentation)
				}
			} else if v.actions.SetTrackerSource != nil {
				v.actions.SetTrackerSource(mc.TrackerSource{AccountID: k.Box, Sender: hit.Sender, Host: hit.Domain}, true)
			}
		case "tracker":
			if c.allowTracker != nil && !card.plain && n > 0 {
				c.allowTracker(id, n)
			}
		case "images":
			if !card.granted && v.actions.GrantImages != nil {
				v.actions.GrantImages(k, m.BodyHash)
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

// Resolve only visible MIME parts in the current card, never paths supplied by
// the page. Reject the whole selection if a stale or duplicate index arrives.
func (c *conversation) saveSelected(id int, raw string, asZIP bool) {
	v := c.view
	if v.state.Locked.Peek() || v.state.Chosen.Peek() != c.selected {
		return
	}
	for _, card := range c.cards {
		if card.id != id || !card.open || card.message == nil {
			continue
		}
		m := card.message
		var files []mail.Attachment
		last := -1
		for value := range strings.SplitSeq(raw, ",") {
			i, err := strconv.Atoi(value)
			if err != nil || i <= last || i >= len(m.Attachments) || embeddedFile(m, m.Attachments[i], c.embedded[id]) {
				return
			}
			files = append(files, m.Attachments[i])
			last = i
		}
		if asZIP {
			if len(files) > 1 && v.actions.SaveAttachmentZIP != nil {
				v.actions.SaveAttachmentZIP(files)
			}
			return
		}
		if len(files) == 1 && v.actions.SaveAttachment != nil {
			v.actions.SaveAttachment(files[0])
		}
		if len(files) > 1 && v.actions.SaveAttachments != nil {
			v.actions.SaveAttachments(files)
		}
		return
	}
}
