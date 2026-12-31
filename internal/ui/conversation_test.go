package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestConversationReader(t *testing.T) {
	ac := account.Account{ID: "one"}
	first := mailmodel.Summary{UID: 1, Validity: 5, Subject: "First", From: "Ada <ada@example.org>", Seen: true, MessageID: "a"}
	reply := mailmodel.Summary{UID: 2, Validity: 5, Subject: "Reply", From: "Grace <grace@example.org>", Parent: "a"}
	single := mailmodel.Summary{UID: 3, Validity: 5, Subject: "Other"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{reply, first, single}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	k := box.Key(reply)
	state.Chosen.Set(k)
	msg := func(r mailmodel.Summary) *mailmodel.Message {
		return &mailmodel.Message{Summary: r, HTML: `<style>body{background:url(https://example.org/pixel)}</style><a href="https://example.org/read">Read</a>`, Raw: []byte("secret"), Attachments: []mailmodel.Attachment{{Name: "file", Data: []byte("secret")}}}
	}
	notification := msg(reply)
	notification.BodyHash = "original"
	const inner = "From: alice@example.org\r\nTo: bob@example.org\r\nSubject: Inner\r\n" +
		"Date: Tue, 1 Jan 2019 12:00:00 +0000\r\nX-Test: secret\r\nContent-Type: text/html\r\n\r\n" +
		"<script>secret</script><img src='https://example.org/tracker'><a href='https://example.org/inner'>Nested</a>"
	notification.Attachments[0] = mailmodel.Attachment{Name: "attachment.eml", IsMessage: true, Data: []byte(inner)}
	notification.HTML += `<p style="color:#2a2a2a">Notification</p>`
	state.Message.Set(notification)
	var grant, respond Key
	var saved, opened string
	var pending func(Key, *mailmodel.Message, error)
	var loading context.Context
	v := NewView(state, Actions{
		GrantImages: func(k Key, hash string) {
			if hash != notification.BodyHash {
				t.Fatal("wrong grant version")
			}
			grant = k
		},
		Respond:        func(k Key, _ *mailmodel.Message, _ string) { respond = k },
		SaveAttachment: func(a mailmodel.Attachment) { saved = a.Name },
		LoadThread: func(ctx context.Context, keys []Key, done func(Key, *mailmodel.Message, error)) {
			loading = ctx
			pending = done
		},
	})
	var snap readerSnapshot
	c := newConversation(v)
	c.openURL = func(url string) { opened = url }
	c.send = func(s readerSnapshot) { snap = s }
	var cmd string
	tt := ui.NewTester(func() {
		c.watch(v.conversationRows(v.threadGroups()), ui.NewSignal[*Key](nil))
		ui.Button("调用").OnClick(func() { c.command(cmd) })
		ui.Button("展开").OnClick(func() { c.expandAll(true) })
		ui.Button("送达").OnClick(func() { pending(box.Key(first), msg(first), nil) })
	}, 600, 400)
	defer tt.Close()
	tt.SetDark(true)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if len(snap.Items) != 2 || snap.Items[0].Open || !snap.Items[1].Open || pending != nil {
		t.Fatal("wrong initial expansion")
	}
	for _, mode := range []string{mc.ImageSmart, mc.ImageAll, mc.ImageStrict} {
		cfg := *state.Config.Peek()
		cfg.ImageModes = map[string]string{ac.ID: mode}
		state.Config.Set(&cfg)
		tt.Frame()
		item := snap.Items[1]
		if item.Allow != (mode != mc.ImageStrict) || item.ImageMode != mode || item.Message != notification || grant != (Key{}) {
			t.Fatal("live image mode", mode, item.Allow, item.ImageMode)
		}
	}
	id := snap.Selected
	action := func(verb string, index int) { cmd = fmt.Sprintf("mailvell:%d:%s:%d", id, verb, index); click("调用") }
	click("展开")
	if pending == nil {
		t.Fatal("missing thread read")
	}
	click("送达")
	patch, prev, urls := snap.patch(nil)
	c.links = urls
	for _, r := range patch.Cards {
		if !patch.Dark || !strings.Contains(r.Body.HTML, "color-scheme:dark") || strings.Contains(r.Body.HTML, "#2a2a2a") != (r.ID == id) {
			t.Fatal("reader must receive dark defaults and the original per-message styles")
		}
		if !r.Body.Sender || r.Body.Notice != "远程图片未加载" || !strings.Contains(r.Body.HTML, "img-src data:;") {
			t.Fatal("missing per-message protection")
		}
	}
	data, _ := json.Marshal(patch)
	tt.SetDark(false)
	tt.Frame()
	light, lightVersion, _ := snap.patch(prev)
	if light.Dark || len(light.Cards) != 2 {
		t.Fatal("switching theme must refresh both HTML documents")
	}
	for _, r := range light.Cards {
		if r.Body == nil || !strings.Contains(r.Body.HTML, "color-scheme:light") {
			t.Fatal("missing light defaults")
		}
	}
	tt.SetDark(true)
	tt.Frame()
	if dark, _, _ := snap.patch(lightVersion); !dark.Dark || len(dark.Cards) != 2 {
		t.Fatal("failed to restore dark theme")
	}
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "c2VjcmV0") {
		t.Fatal("raw bytes passed to web page")
	}
	action("images", 0)
	next, _, _ := snap.patch(prev)
	if grant != k || len(next.Cards) != 1 || next.Cards[0].ID != id || len(next.Cards[0].Body.resources) != 1 || strings.Contains(next.Cards[0].Body.HTML, "https://example.org/pixel") {
		t.Fatal("policy change leaked or rebuilt sibling")
	}
	var source mc.TrackerSource
	v.actions.SetTrackerSource = func(r mc.TrackerSource, allow bool) {
		if !allow {
			t.Fatal("unexpected removal")
		}
		source = r
	}
	c.trackerFor = func(cardID, tracker int) (mailhtml.Tracker, bool) {
		return mailhtml.Tracker{Domain: "images.example.org", Sender: "grace@example.org", Documentation: "https://images.example.org/help"}, cardID == id && tracker == 7
	}
	action("tracker-help", 9)
	action("tracker-source", 9)
	if opened != "" || source.Host != "" {
		t.Fatal("accepted stale command")
	}
	action("tracker-help", 7)
	if opened != "https://images.example.org/help" || source.Host != "" {
		t.Fatal("help must not grant access")
	}
	opened = ""
	action("tracker-source", 7)
	if source != (mc.TrackerSource{AccountID: ac.ID, Sender: "grace@example.org", Host: "images.example.org"}) {
		t.Fatal(source)
	}
	source = mc.TrackerSource{}
	var released []int
	c.allowTracker = func(cardID, tracker int) {
		if cardID != id {
			t.Fatal("tracker directed to wrong card")
		}
		released = append(released, tracker)
	}
	action("tracker", 0)
	action("tracker", 7)
	action("tracker", 8) // Same source, separate opaque IDs.
	if source.Host != "" || !slices.Equal(released, []int{7, 8}) {
		t.Fatal("invalid tracker command", released)
	}
	nested := next.Cards[0].Body.Files[0].Message
	if nested == nil || nested.Subject != "Inner" || nested.From != "alice@example.org" || nested.To != "bob@example.org" || nested.Date == "" {
		t.Fatal("invalid attached message headers")
	}
	if nested.Body.CanLoad || nested.Body.Notice != "远程图片未加载" || !strings.Contains(nested.Body.HTML, "Nested") || !strings.Contains(nested.Body.HTML, "img-src data:;") || strings.Contains(nested.Body.HTML, "data-mailvell-src") {
		t.Fatal("invalid attached message preview")
	}
	action("save", 1)
	action("link", -1)
	action("respond", 3)
	if saved != "" || opened != "" || respond.UID != 0 {
		t.Fatal("invalid command accepted")
	}
	action("save", 0)
	action("link", 0)
	action("respond", 1)
	if saved != "attachment.eml" || opened != "https://example.org/read" || respond.UID != 0 {
		t.Fatal("wrong command target")
	}
	action("link", nested.LinkOffset)
	if opened != "https://example.org/inner" {
		t.Fatal("wrong nested link")
	}
	replacement := msg(reply)
	replacement.BodyHash = "replaced"
	state.Message.Set(replacement)
	tt.Frame()
	grant = Key{}
	action("images", 0) // Old page command arriving after replacement.
	if grant != (Key{}) || snap.Items[1].Allow || snap.Selected == id {
		t.Fatal("a different body inherited image access")
	}
	state.Chosen.Set(box.Key(single))
	state.Message.Set(&mailmodel.Message{Summary: single, Body: "Hi\n> reply\nhttps://example.org"})
	tt.Frame()
	if loading.Err() == nil || len(snap.Items) != 1 || snap.Items[0].Allow {
		t.Fatal("thread lifetime or permission leak")
	}
	click("送达")
	saved = ""
	action("tracker", 9)
	if !slices.Equal(released, []int{7, 8}) {
		t.Fatal("stale tracker grant")
	}
	action("save", 0)
	if saved != "" || len(snap.Items) != 1 {
		t.Fatal("stale action or body")
	}
	plain, _, _ := snap.patch(nil)
	if len(plain.Cards[0].Body.Plain) != 3 || plain.Cards[0].Body.Plain[1].Depth != 1 {
		t.Fatal("plain text lost quote")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestConversationHeaderTargetsSelection(t *testing.T) {
	ac := account.Account{ID: "one"}
	first := mailmodel.Summary{UID: 1, Validity: 5, Subject: "First", MessageID: "a", Seen: true}
	reply := mailmodel.Summary{UID: 2, Validity: 5, Subject: "Reply", Parent: "a", Headers: mailmodel.MessageHeaders{ListPost: "<mailto:team@example.org>"}}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{reply, first}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	state.Chosen.Set(box.Key(reply))
	state.Message.Set(&mailmodel.Message{Summary: reply})
	var replied, moved Key
	v := NewView(state, Actions{
		Respond: func(k Key, _ *mailmodel.Message, _ string) { replied = k },
		Move:    func(k Key, _, _ string) { moved = k },
	})
	c := newConversation(v)
	var last readerSnapshot
	c.send = func(s readerSnapshot) { last = s }
	tt := ui.NewTester(func() {
		pane := ui.Column().Style(full)
		pane.Children(func() {
			rows := v.conversationRows(v.threadGroups())
			v.conversationHeader(rows, c)
			c.watch(rows, ui.NewSignal[*Key](nil))
		})
	}, 480, 520)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(label, err, tt.Texts())
		}
	}
	expand, ok := tt.Find("全部展开")
	collapse, found := tt.Find("全部收起")
	replyButton, hasReply := tt.Find("回复")
	mark, hasMark := tt.Find("标为已读")
	list, hasList := tt.Find("回复至邮件列表")
	if !ok || !found || !hasReply || !hasMark || !hasList || replyButton.X >= mark.X || mark.X >= expand.X || expand.X >= collapse.X || collapse.X >= list.X {
		t.Fatal("thread actions must follow message actions", tt.Texts())
	}
	click("回复")
	before := last.Focus
	click("全部收起")
	if last.Focus == before || last.Selected != last.Items[1].ID {
		t.Fatal("collapse did not retarget the selected header")
	}
	tt.Resize(920, 520)
	if replied != box.Key(reply) || last.Items[1].Open {
		t.Fatal("incorrect initial action")
	}
	state.Chosen.Set(box.Key(first))
	state.Message.Set(&mailmodel.Message{Summary: first})
	tt.Frame()
	if tt.HasText("回复至邮件列表") {
		t.Fatal("list action remained after switching messages")
	}
	click("归档邮件")
	click("回复")
	if replied != box.Key(first) || moved != replied || !last.Items[0].Open {
		t.Fatal("native action targeted stale mail")
	}
	click("全部展开")
	if !last.Items[1].Open {
		t.Fatal("expand all failed")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestConversationPermissionIdentity(t *testing.T) {
	original := Key{Box: "one", Folder: "INBOX", Validity: 3, UID: 1}
	for _, other := range []Key{
		{Box: "two", Folder: "INBOX", Validity: 3, UID: 1},
		{Box: "one", Folder: "Archive", Validity: 3, UID: 1},
		{Box: "one", Folder: "INBOX", Validity: 4, UID: 1},
		{Box: "one", Folder: "INBOX", Validity: 3, UID: 2},
	} {
		c := newConversation(&View{})
		c.reconcile([]Row{{Key: original}}, original, false)
		c.cards[0].granted = true
		c.reconcile([]Row{{Key: other}}, other, false)
		if c.cards[0].granted {
			t.Fatal("grant crossed identities", other)
		}
		c.cancel()
	}
}

func TestReaderToolbarOverflow(t *testing.T) {
	ac := account.Account{ID: "one"}
	r := mailmodel.Summary{UID: 1, Validity: 1, Seen: true}
	b := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{r}, Folders: []mailmodel.Folder{{Name: "INBOX", Selectable: true}, {Name: "Project", Selectable: true}}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, b)
	state.Chosen.Set(b.Key(r))
	state.Message.Set(&mailmodel.Message{Summary: r})
	var mode, folder string
	v := NewView(state, Actions{
		Respond:  func(_ Key, _ *mailmodel.Message, action string) { mode = action },
		Move:     func(_ Key, dest, _ string) { folder = dest },
		CopyMIME: func(Key) {},
	})
	tt := ui.NewTester(func() {
		ui.Column().Style(full).Children(func() { v.conversationToolbar(func() []Row { return []Row{{Key: b.Key(r), Summary: r}} }, nil, nil) })
	}, 900, 300)
	defer tt.Close()
	tt.SetSystemMenus(true)
	labels := []string{"回复", "全部回复", "转发", "归档邮件", "移至废纸篓", "移动到", "标为未读", "复制原始 MIME"}
	previous := len(labels)
	for width := 900; width >= 80; width -= 10 {
		tt.Resize(float32(width), 300)
		count := 0
		var right float32
		first, _ := tt.Find("回复")
		for i, label := range labels {
			if rect, ok := tt.Find(label); ok {
				if rect.W != first.W || rect.H != first.H || rect.Y != first.Y {
					t.Fatal("inconsistent icon button bounds", label, rect, first)
				}
				if i != count || rect.X < right || rect.X+rect.W > float32(width)+1 {
					t.Fatal(width, label, rect, tt.Texts())
				}
				right = rect.X + rect.W
				count++
			}
		}
		if count > previous || previous-count > 1 {
			t.Fatal("unexpected overflow step", width, previous, count)
		}
		previous = count
		more, ok := tt.Find("More")
		if ok != (count < len(labels)) {
			t.Fatal("overflow visibility", width, count, tt.Texts())
		}
		if !ok {
			continue
		}
		if more.X < right || more.X+more.W > float32(width)+1 {
			t.Fatal("menu outside toolbar", width, more)
		}
		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(tt.Menu(), labels[count:]) {
			t.Fatal(width, tt.Menu(), labels[count:])
		}
		tt.CloseMenu()
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("全部回复"); err != nil || mode != "全部回复" {
		t.Fatal(err, mode)
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("移动到", "Project"); err != nil || folder != "Project" {
		t.Fatal(err, folder)
	}
	tt.Resize(900, 300)
	if tt.HasText("More") || !tt.HasText("复制原始 MIME") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestSingleMessageHeaderPosition(t *testing.T) {
	ac := account.Account{ID: "one"}
	short := mailmodel.Summary{UID: 1, Validity: 1, Subject: "Hello", Seen: true}
	long := mailmodel.Summary{UID: 2, Validity: 1, Subject: strings.Repeat("很长的邮件标题 ", 14)}
	b := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{short, long}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, b)
	state.Chosen.Set(b.Key(short))
	v := NewView(state, Actions{})
	c := newConversation(v)
	var latest int
	c.send = func(s readerSnapshot) { latest = s.Thread }
	tt := ui.NewTester(func() {
		ui.Column().Style(full).Children(func() {
			rows := v.conversationRows(v.threadGroups())
			v.conversationHeader(rows, c)
			c.watch(rows, ui.NewSignal[*Key](nil))
			ui.Text("正文起点")
		})
	}, 420, 520)
	defer tt.Close()
	c.showSubject(latest)
	for _, size := range []string{TextSizeStandard, TextSizeLargest} {
		state.TextSize.Set(size)
		tt.Frame()
		before, ok := tt.Find("正文起点")
		if !ok {
			t.Fatal("missing content")
		}
		for _, r := range []mailmodel.Summary{long, short} {
			oldID, oldTitle := latest, c.displayedSubject.Peek()
			state.Chosen.Set(b.Key(r))
			for _, m := range []*mailmodel.Message{nil, {Summary: r, Body: "Text"}} {
				state.Message.Set(m)
				tt.Frame()
				if m == nil {
					if c.showSubject(oldID) || c.displayedSubject.Peek() != oldTitle {
						t.Fatal("subject changed before incoming page was presented")
					}
				} else {
					if !c.showSubject(latest) || c.displayedSubject.Peek() != r.Subject {
						t.Fatal("missing subject after page swap")
					}
					tt.Frame()
				}
				if after, ok := tt.Find("正文起点"); !ok || after.Y != before.Y {
					t.Fatalf("content moved at %s: %v -> %v", size, before.Y, after.Y)
				}
			}
		}
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestToolbarSwitchKeepsButtons(t *testing.T) {
	ac := account.Account{ID: "one"}
	first := mailmodel.Summary{UID: 1, Validity: 1, Subject: "First", Seen: true}
	second := mailmodel.Summary{UID: 2, Validity: 1, Subject: "Second", Seen: true}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{first, second}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	state.Chosen.Set(box.Key(first))
	state.Message.Set(&mailmodel.Message{Summary: first})
	var replies []Key
	v := NewView(state, Actions{Respond: func(k Key, m *mailmodel.Message, mode string) {
		if m == nil || box.Key(m.Summary) != k || mode != "回复" {
			t.Fatal("wrong reply body")
		}
		replies = append(replies, k)
	}})
	tt := ui.NewTester(func() {
		ui.Column().Style(full).Children(func() { v.conversationHeader(v.conversationRows(v.threadGroups()), newConversation(v)) })
	}, 600, 420)
	defer tt.Close()
	controls := []string{"邮件操作栏", "回复", "全部回复", "转发", "归档邮件", "移至废纸篓", "移动到", "标为未读"}
	before := make(map[string]ui.AccessInfo)
	for _, name := range controls {
		info, ok := tt.AccessNamed(name)
		if !ok {
			t.Fatal("missing control", name)
		}
		before[name] = info
	}
	check := func() {
		t.Helper()
		tt.Frame()
		for name, initial := range before {
			if now, ok := tt.AccessNamed(name); !ok || now.ID != initial.ID || now.Bounds != initial.Bounds || now.Disabled != initial.Disabled {
				t.Fatalf("%s changed: ID %d -> %d, disabled %v", name, initial.ID, now.ID, now.Disabled)
			}
		}
	}
	// Compare the entire toolbar before any click changes hover or focus.
	pixels := func() []byte {
		img := tt.Image()
		bar := before["邮件操作栏"].Bounds
		return slices.Clone(img.Pix[int(bar.Y)*img.Stride : int(bar.Y+bar.H)*img.Stride])
	}
	original := pixels()
	state.Chosen.Set(box.Key(second))
	state.Message.Set(nil)
	state.StatusKind.Set(StatusReading)
	check()
	if !slices.Equal(original, pixels()) {
		t.Fatal("toolbar pixels changed while loading")
	}
	if err := tt.Click("回复"); err != nil {
		t.Fatal(err)
	}
	if len(replies) > 0 {
		t.Fatal("used previous body")
	}
	state.Message.Set(&mailmodel.Message{Summary: second})
	state.StatusKind.Set(StatusPlain)
	check()
	if !slices.Equal(replies, []Key{box.Key(second)}) {
		t.Fatal("pending reply", replies)
	}
	state.Chosen.Set(box.Key(first))
	state.Message.Set(nil)
	state.StatusKind.Set(StatusReading)
	check()
	if err := tt.Click("回复"); err != nil {
		t.Fatal(err)
	}
	state.Chosen.Set(box.Key(second))
	check()
	state.Message.Set(&mailmodel.Message{Summary: second})
	state.StatusKind.Set(StatusPlain)
	check()
	if len(replies) != 1 {
		t.Fatal("stale reply")
	}
	state.Message.Set(nil)
	state.StatusKind.Set(StatusReading)
	check()
	if err := tt.Click("回复"); err != nil {
		t.Fatal(err)
	}
	state.StatusKind.Set(StatusPlain)
	tt.Frame()
	if button, ok := tt.AccessNamed("回复"); !ok || !button.Disabled {
		t.Fatal("reply available after failed read")
	}
	state.Message.Set(&mailmodel.Message{Summary: second})
	check()
	if len(replies) != 1 {
		t.Fatal("failed read left pending reply")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestConversationRestoresLocalCardsAndAnchor(t *testing.T) {
	ac := account.Account{ID: "one"}
	first := mailmodel.Summary{UID: 1, Validity: 7, MessageID: "a", Cached: true}
	reply := mailmodel.Summary{UID: 2, Validity: 7, Parent: "a"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{reply, first}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	k, other := box.Key(reply), box.Key(first)
	state.Chosen.Set(k)
	state.Resume = &ReadingSession{Selected: k, Cards: []CardState{{Key: k}, {Key: other, Open: true}}, Body: Position{Key: other, Offset: 155}}
	var local []Key
	v := NewView(state, Actions{
		LoadCachedThread: func(_ context.Context, keys []Key, _ func(Key, *mailmodel.Message, error)) { local = keys },
		LoadThread:       func(context.Context, []Key, func(Key, *mailmodel.Message, error)) { t.Fatal("unexpected network read") },
	})
	var last readerSnapshot
	c := newConversation(v)
	c.send = func(s readerSnapshot) { last = s }
	tt := ui.NewTester(func() {
		c.watch(v.conversationRows(v.threadGroups()), ui.NewSignal[*Key](nil))
		ui.Button("滚动").OnClick(func() {
			c.command(fmt.Sprintf("mailvell:%d:position:91", last.Items[0].ID))
			c.command("mailvell:99999:position:17")
		})
	}, 600, 400)
	defer tt.Close()
	patch, prev, _ := last.patch(nil)
	if !slices.Equal(local, []Key{other}) || len(last.Items) != 2 || !last.Items[0].Open || last.Items[1].Open || patch.Resume == nil || patch.Resume.ID != last.Items[0].ID || patch.Resume.Offset != 155 {
		t.Fatal("incorrect restored conversation")
	}
	if again, _, _ := last.patch(prev); again.Resume != nil {
		t.Fatal("replayed anchor")
	}
	if err := tt.Click("滚动"); err != nil {
		t.Fatal(err)
	}
	if got := state.BodyPosition.Peek(); got.Key != other || got.Offset != 91 {
		t.Fatal(got)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestFirstSelectionKeepsEmptyReaderUntilPresented(t *testing.T) {
	ac := account.Account{ID: "one"}
	mail := mailmodel.Summary{UID: 1, Validity: 1, Subject: "First mail"}
	box := &Mailbox{Account: ac, Folder: "Apache", Items: []mailmodel.Summary{mail}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	v := NewView(state, Actions{})
	c := newConversation(v)
	var latest int
	c.send = func(s readerSnapshot) { latest = s.Thread }
	tt := ui.NewTester(func() {
		c.pane(v.conversationRows(v.threadGroups()), ui.NewSignal[*Key](nil), func() { ui.Text("正文起点") })
	}, 480, 600)
	defer tt.Close()
	before := slices.Clone(tt.Image().Pix)
	state.Chosen.Set(box.Key(mail))
	tt.Frame()
	if latest == 0 || c.showSubject(latest+1) || !slices.Equal(before, tt.Image().Pix) {
		t.Fatal("selection painted before the matching page was ready")
	}
	if !c.showSubject(latest) {
		t.Fatal("page not presented")
	}
	tt.Frame()
	if tt.HasText("选择一封邮件阅读") || !tt.HasText(mail.Subject) || slices.Equal(before, tt.Image().Pix) {
		t.Fatal("cover did not release")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestConversationViewedRequiresCurrentLoadedOpenCard(t *testing.T) {
	ac := account.Account{ID: "one"}
	first := mailmodel.Summary{UID: 1, Validity: 7, MessageID: "a"}
	reply := mailmodel.Summary{UID: 2, Validity: 7, Parent: "a"}
	b := &Mailbox{Account: ac, Folder: "INBOX", Items: []mailmodel.Summary{reply, first}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, b)
	chosen, k := b.Key(first), b.Key(reply)
	state.Chosen.Set(chosen)
	var got []Key
	v := NewView(state, Actions{ThreadSeen: func(k Key) { got = append(got, k) }})
	c := newConversation(v)
	c.reconcile([]Row{{Key: chosen, Summary: first}, {Key: k, Summary: reply}}, chosen, false)
	defer c.cancel()
	card := c.find(k)
	if !card.open {
		t.Fatal("unread reply must open")
	}
	send := func(focus int) { c.command(fmt.Sprintf("mailvell:%d:viewed:%d", card.id, focus)) }
	send(c.focus)
	card.message = &mailmodel.Message{Summary: reply}
	send(c.focus - 1)
	card.open = false
	send(c.focus)
	card.open = true
	state.Chosen.Set(k)
	send(c.focus)
	state.Chosen.Set(chosen)
	if len(got) != 0 {
		t.Fatal("accepted stale, collapsed or pending receipt", got)
	}
	send(c.focus)
	send(c.focus)
	if !slices.Equal(got, []Key{k}) || state.Chosen.Peek() != chosen {
		t.Fatal("expected one receipt with stable selection", got)
	}
}

func TestConversationScopedCommands(t *testing.T) {
	b := &Mailbox{Account: account.Account{ID: "work"}, Folder: "INBOX"}
	s := mailmodel.Summary{UID: 1, Validity: 3, To: "One <one@example.org>, Two <two@example.org>"}
	st := NewState(&mc.Config{}, b)
	st.Chosen.Set(b.Key(s))
	var saved, zipped []mailmodel.Attachment
	v := NewView(st, Actions{SaveAttachmentZIP: func(files []mailmodel.Attachment) { zipped = files }, SaveAttachments: func(files []mailmodel.Attachment) { saved = files }, SaveAttachment: func(f mailmodel.Attachment) { saved = []mailmodel.Attachment{f} }})
	c := newConversation(v)
	c.selected = b.Key(s)
	item := &cardState{id: 7, open: true, row: Row{Key: c.selected, Summary: s}, message: &mailmodel.Message{Summary: s, Attachments: []mailmodel.Attachment{{Name: "first"}, {Name: "second"}, {Name: "third"}}}}
	c.cards = []*cardState{item}
	var cmd string
	tt := ui.NewTester(func() { ui.Button("调用").OnClick(func() { c.command(cmd) }) }, 360, 200)
	defer tt.Close()
	run := func(text string) {
		t.Helper()
		cmd = "mailvell:" + text
		if err := tt.Click("调用"); err != nil {
			t.Fatal(err)
		}
	}
	run("7:copy-to:1")
	run("7:copy-to:4")
	if tt.Clipboard() != "two@example.org" {
		t.Fatal(tt.Clipboard())
	}
	run("7:save-selected:0,2")
	if len(saved) != 2 || saved[0].Name != "first" || saved[1].Name != "third" {
		t.Fatal(saved)
	}
	saved = nil
	run("7:zip-selected:0,2")
	if len(zipped) != 2 || zipped[0].Name != "first" || zipped[1].Name != "third" || saved != nil {
		t.Fatal(zipped, saved)
	}
	zipped = nil
	for _, text := range []string{"7:zip-selected:1", "7:zip-selected:1,1", "7:zip-selected:0,3", "8:zip-selected:0,2", "8:save-selected:0", "7:save-selected:2,0", "7:save-selected:1,1", "7:save-selected:0,3", "7:save-selected:-1", "7:save-selected:0,", "7:save-selected:0,path"} {
		run(text)
		if saved != nil {
			t.Fatal(text, saved)
		}
	}
	item.open = false
	run("7:zip-selected:0,2")
	run("7:save-selected:0")
	item.open = true
	st.Chosen.Set(Key{})
	run("7:zip-selected:0,2")
	run("7:save-selected:0")
	if saved != nil || zipped != nil {
		t.Fatal(saved)
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
