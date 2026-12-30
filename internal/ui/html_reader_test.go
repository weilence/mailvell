package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func syntheticReader(n int) readerSnapshot {
	s := readerSnapshot{Thread: 1, Selected: 1, Focus: 1, Scale: 1}
	for i := 1; i <= n; i++ {
		item := readerItem{ID: i, Row: mail.Summary{Subject: "Test", From: "Alex <user@example.org>", To: "Team <team@example.org>", Seen: true}}
		if i == 1 {
			item.Open = true
			item.Message = &mail.Message{HTML: "<p>Hello</p>"}
		}
		s.Items = append(s.Items, item)
	}
	return s
}

// Structural budgets apply on any machine, regardless of timer resolution.
func TestReaderIncrementalBudget(t *testing.T) {
	for _, n := range []int{1, 27, 500} {
		s := syntheticReader(n)
		initial, prev, _ := s.patch(nil)
		if len(initial.Order) != n || len(initial.Cards) != n {
			t.Fatal("incomplete first render")
		}
		copyOfMessage := *s.Items[0].Message
		s.Items[0].Message = &copyOfMessage
		repeat, _, _ := s.patch(prev)
		if !repeat.unchanged(prev) {
			t.Fatal("duplicate patch")
		}
		s.Focus++
		focus, _, _ := s.patch(prev)
		if focus.unchanged(prev) || len(focus.Cards) != 0 || focus.Order != nil {
			t.Fatal("navigation rebuilt content")
		}
		s.Items[n-1].Row.Preview = "Updated"
		p, _, links := s.patch(prev)
		b, err := json.Marshal(p)
		if err != nil || len(b) > 1024 || p.Order != nil || len(p.Cards) != 1 || p.Cards[0].ID != n || p.Cards[0].Body != nil || len(links) > 0 {
			t.Fatal("one header update exceeded budget", n, len(b), err)
		}
		clearPatch, _, _ := (readerSnapshot{}).patch(prev)
		if clearPatch.Order == nil || len(clearPatch.Order) != 0 {
			t.Fatal("empty selection did not remove previous DOM")
		}
	}
}

func TestReaderCoalescing(t *testing.T) {
	updates := make(chan readerSnapshot, 1)
	hit := syntheticReader(1)
	pending := syntheticReader(1)
	pending.Items[0].Message = nil
	queueReaderUpdate(updates, pending)
	select {
	case header := <-updates:
		if header.Selected != 1 || header.Items[0].Message != nil {
			t.Fatal("missing header")
		}
	default:
		t.Fatal("delayed header")
	}
	queueReaderUpdate(updates, pending)
	queueReaderUpdate(updates, hit)
	if len(updates) != 1 || (<-updates).Items[0].Message == nil {
		t.Fatal("body was delayed")
	}
	queueReaderUpdate(updates, hit)
	queueReaderUpdate(updates, readerSnapshot{})
	if len(updates) != 1 || (<-updates).Thread != 0 {
		t.Fatal("stale selection")
	}
}

func BenchmarkReaderPatch(b *testing.B) {
	for _, n := range []int{1, 27, 500} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := syntheticReader(n)
			_, prev, _ := s.patch(nil)
			b.ReportAllocs()
			var size int
			for b.Loop() {
				s.Items[n-1].Row.Seen = !s.Items[n-1].Row.Seen
				p, next, _ := s.patch(prev)
				data, err := json.Marshal(p)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
				prev = next
			}
			b.ReportMetric(float64(size), "wire-B/op")
		})
	}
}

func TestReaderSwapScope(t *testing.T) {
	s := syntheticReader(1)
	s.scope = Key{Box: "test-account", Folder: "private-folder", Validity: 3}
	_, prev, _ := s.patch(nil)
	for _, scope := range []Key{s.scope, {Box: "second-account", Folder: s.scope.Folder, Validity: 3}, {Box: s.scope.Box, Folder: "other-folder", Validity: 3}, {Box: s.scope.Box, Folder: s.scope.Folder, Validity: 4}} {
		next := s
		next.scope = scope
		patch, _, _ := next.patch(prev)
		if patch.Reset != (scope != s.scope) {
			t.Fatal("incorrect mailbox boundary")
		}
		data, err := json.Marshal(patch)
		if err != nil || strings.Contains(string(data), scope.Box) || strings.Contains(string(data), scope.Folder) {
			t.Fatal("mailbox identity crossed the bridge", err)
		}
	}
}

func TestReaderMenu(t *testing.T) {
	var host *ui.Context
	tt := ui.NewTester(func() { host = ui.Current() }, 360, 500)
	defer tt.Close()
	var opened string
	const want = "https://example.org/second"
	c := &conversation{links: map[int][]string{1: {"https://example.org/first"}, 2: {want}}, openURL: func(url string) { opened = url }}
	menu := func(ref, selection string) []*mygo.MenuItem {
		e := &mygo.ContextMenuEvent{LinkURL: ref, SelectionText: selection, Menu: mygo.NewMenu([]*mygo.MenuItem{
			{ID: "reload"}, {ID: "copyLink"}, {ID: "copy"}, {ID: "print"}, {ID: "selectAll"},
		})}
		c.readerMenu(host, e)
		return e.Menu.Items()
	}
	for _, ref := range []string{"", want, "https://mailvell-preview.invalid/link/0#3", "https://mailvell-preview.invalid/link/-1#2"} {
		if items := menu(ref, ""); len(items) != 1 || items[0].Label != "全选" {
			t.Fatal(ref, items)
		}
	}
	items := menu("https://mailvell-preview.invalid/link/0#2", "selected")
	if len(items) != 4 || items[0].ID != "copy" || items[1].Label != "打开链接" || items[2].Label != "复制链接地址" || items[3].ID != "selectAll" {
		t.Fatal(items)
	}
	items[1].Click(nil, nil)
	items[2].Click(nil, nil)
	tt.Frame()
	tt.Frame()
	if opened != want || tt.Clipboard() != want {
		t.Fatal(opened, tt.Clipboard())
	}
	opened = ""
	delete(c.links, 2)
	items[1].Click(nil, nil)
	tt.Frame()
	if opened != "" {
		t.Fatal("opened stale link")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestReaderBrowserLinks(t *testing.T) {
	s := syntheticReader(2)
	s.Items[0].Message = &mail.Message{Body: "查看 example.org/path，或 https://example.org/a?x=1&b=2。"}
	s.Items[1].Open = true
	s.Items[1].Message = &mail.Message{HTML: `<a href="https://example.org/b" target="_blank">打开</a> www.example.org`}
	patch, _, links := s.patch(nil)
	if patch.Cards[0].Body.Plain[0].Runs[1].Link != 1 || !strings.Contains(patch.Cards[1].Body.HTML, "mailvell-preview.invalid/link/1") {
		t.Fatal("missing rendered links")
	}
	c := newConversation(NewView(NewState(&mc.Config{}, &Mailbox{}), Actions{}))
	c.links = links
	for _, item := range s.Items {
		c.cards = append(c.cards, &cardState{id: item.ID, open: true, message: item.Message})
	}
	var command string
	tt := ui.NewTester(func() {
		c.openURL = browserOpener(ui.Current())
		ui.Button("打开").OnClick(func() {
			if strings.HasPrefix(command, "https://") {
				e := &mygo.NavigateEvent{URL: command, UserInitiated: true}
				if id, index, ok := readerNavigation(e); ok {
					c.dispatch(id, "link", index)
				}
				return
			}
			c.command(command)
		})
	}, 600, 400)
	defer tt.Close()
	click := func(cmd string) {
		t.Helper()
		command = cmd
		if err := tt.Click("打开"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	for _, cmd := range []string{"1:link:0", "1:link:1", "2:link:0", "2:link:1", "3:link:0", "1:link:2"} {
		click("mailvell:" + cmd)
	}
	want := []string{"https://example.org/path", "https://example.org/a?x=1&b=2", "https://example.org/b", "https://www.example.org"}
	if !slices.Equal(tt.OpenedURLs(), want) {
		t.Fatal(tt.OpenedURLs())
	}
	const ref = "https://mailvell-preview.invalid/link/1#2"
	click(ref)
	c.cards[1].open = false
	click(ref)
	c.cards[1].open = true
	c.view.state.Locked.Set(true)
	click(ref)
	c.view.state.Locked.Set(false)
	click("https://mailvell-preview.invalid/link/4#2")
	if !slices.Equal(tt.OpenedURLs(), append(want, "https://www.example.org")) {
		t.Fatal(tt.OpenedURLs())
	}
	tt.FailOpenURL(fmt.Errorf("no browser"))
	click("mailvell:1:link:0")
	if !tt.HasText("无法打开浏览器，请检查默认浏览器设置或右键复制链接地址") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestReaderNavigation(t *testing.T) {
	const ref = "https://mailvell-preview.invalid/link/1#2"
	for _, tc := range []struct {
		raw                 string
		user, blocked, link bool
	}{
		{ref, true, true, true},
		{ref, false, true, false},
		{ref + "extra", true, true, false},
		{"https://example.org/", true, true, false},
		{"https://mailvell-preview.invalid/link/-1#2", true, true, false},
		{"about:srcdoc", false, false, false},
		{"about:blank", false, false, false},
		{"about:blank", true, true, false},
	} {
		e := &mygo.NavigateEvent{URL: tc.raw, UserInitiated: tc.user}
		id, index, ok := readerNavigation(e)
		if e.DefaultPrevented() != tc.blocked || ok != tc.link || ok && (id != 2 || index != 1) {
			t.Errorf("%+v: blocked=%t, id=%d index=%d link=%t", tc, e.DefaultPrevented(), id, index, ok)
		}
	}
}
