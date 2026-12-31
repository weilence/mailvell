package ui

import (
	"image/color"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestThreadListUsesContinuousTintAndConsistentSelection(t *testing.T) {
	box := &Mailbox{
		Account: account.Account{ID: "test"}, Folder: "INBOX",
		Items: []mail.Summary{
			{UID: 3, Parent: "first", From: "Ada", Subject: "Re: Planning", Preview: "The latest reply"},
			{UID: 2, MessageID: "first", From: "Ada", Subject: "Planning", Preview: "The original message"},
			{UID: 1, From: "Grace", Subject: "Unrelated", Preview: "A separate email"},
		},
	}
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		t.Run(theme.name, func(t *testing.T) {
			state := NewState(&mc.Config{}, box)
			v := NewView(state, Actions{})
			tt := ui.NewTesterWith(func() { v.messageList(v.threadGroups(), nil) }, 360, 500, ui.TesterOptions{Dark: theme.dark})
			defer tt.Close()
			rect := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatal("missing", label, tt.Texts())
				}
				return r
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			background := func(label string) color.RGBA {
				r := rect(label)
				return tt.Image().RGBAAt(int(r.X)+7, int(r.Y+r.H/2))
			}
			countHasColor := func(want func(color.RGBA) bool) bool {
				r := rect("2")
				img := tt.Image()
				for y := int(r.Y); y < int(r.Y+r.H); y++ {
					for x := int(r.X); x < int(r.X+r.W); x++ {
						if want(img.RGBAAt(x, y)) {
							return true
						}
					}
				}
				return false
			}

			const head, child, other = "Ada Re: Planning，线程 2 封，2 封未读", "Ada Planning", "Grace Unrelated"
			sender, subject, button := rect("Ada"), rect("Re: Planning"), rect("展开线程")
			subjectMid := subject.Y + subject.H/2
			if button.Y < sender.Y+sender.H || subjectMid < button.Y || subjectMid > button.Y+button.H ||
				button.X < subject.X+subject.W {
				t.Fatal("the disclosure should sit to the right of the subject, below the sender")
			}
			plain := background(other)

			if background(head) != plain || !countHasColor(func(c color.RGBA) bool { return int(c.B)-int(c.R) > 65 }) {
				t.Fatal("collapsed thread should show the blue count on the regular list background")
			}
			click("展开线程")
			tt.MoveTo(ui.Point{})
			if rect(head).H != threadHeadingHeight || rect(child).H != rect(other).H {
				t.Fatal("thread children should use normal message row height", rect(head), rect(child), rect(other))
			}
			tint := background(head)
			if tint == plain || background(child) != tint || background(other) != plain {
				t.Fatal("expanded header and children should share one tint", tint, background(child), plain, background(other))
			}
			divider := func(label string) color.RGBA {
				t.Helper()
				r := rect(label)
				img := tt.Image()
				// MyGo snaps the row edge to the nearest pixel, even when the
				// toolbar above the list leaves a fractional layout coordinate.
				x, y := int(r.X+r.W/2), int(math.Round(float64(r.Y)))
				above, line, below := img.RGBAAt(x, y-1), img.RGBAAt(x, y), img.RGBAAt(x, y+1)
				if line == above || line == below {
					t.Fatalf("missing one-pixel divider before %q at y=%d: above=%v line=%v below=%v", label, y, above, line, below)
				}
				return line
			}
			if a, b := divider(child), divider(other); a != b {
				t.Fatalf("inconsistent thread and standalone dividers: %v and %v", a, b)
			}
			click(head)
			selected := background(head)
			if selected == tint || !countHasColor(func(c color.RGBA) bool { return int(c.B)-int(c.R) > 65 }) {
				t.Fatal("selected thread should keep its blue disclosure on the light selection")
			}
			click(child)
			divider(child)
			if background(child) != selected || background(head) != tint {
				t.Fatal("selecting a child should preserve its thread tint and use the same selection color")
			}
			click(other)
			divider(other)
			if background(other) != selected || background(child) != tint {
				t.Fatal("selecting a standalone mail should use the same selection color")
			}
			click("收起线程")
			tt.MoveTo(ui.Point{})
			if _, visible := tt.Find(child); visible || background(head) != plain {
				t.Fatal("closing an unselected thread should remove the tint and its child rows")
			}
			if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
				t.Fatal(tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

func TestThreadsGroupRepliesWithoutUsingSubject(t *testing.T) {
	box := Mailbox{Items: []mail.Summary{
		{UID: 12, Validity: 1, MessageID: "latest", Parent: "middle", Subject: "Updated subject"},
		{UID: 11, Validity: 1, MessageID: "unrelated", Subject: "Same subject"},
		{UID: 10, Validity: 1, MessageID: "middle", Parent: "first"},
		{UID: 9, Validity: 1, MessageID: "first", Subject: "Same subject", Seen: true},
		{UID: 8, Validity: 1, MessageID: "sibling-a", Parent: "missing"},
		{UID: 7, Validity: 1, MessageID: "sibling-b", Parent: "missing"},
		{UID: 6, Validity: 1, MessageID: "dup"},
		{UID: 5, Validity: 1, MessageID: "dup"},
		{UID: 4, Validity: 1, Parent: "dup"},
		{UID: 3, Validity: 1, MessageID: "cycle-a", Parent: "cycle-b"},
		{UID: 2, Validity: 1, MessageID: "cycle-b", Parent: "cycle-a"},
		{UID: 1, Validity: 2, Parent: "first"},
	}}
	groups := box.threads()
	want := [][]uint32{{12, 10, 9}, {11}, {8, 7}, {6}, {5}, {4}, {3, 2}, {1}}
	if len(groups) != len(want) {
		t.Fatalf("expected %d threads, got %d", len(want), len(groups))
	}
	for i, group := range groups {
		var ids []uint32
		for _, row := range group {
			ids = append(ids, row.Key.UID)
		}
		if !slices.Equal(ids, want[i]) {
			t.Errorf("thread %d: %v, want %v", i, ids, want[i])
		}
	}
	if header := groups[0][0]; header.Unread != 2 || len(header.Members) != 3 {
		t.Fatal(header)
	}
	originalKey := box.Key(box.Items[0])
	box.Items = append([]mail.Summary{{UID: 13, Validity: 1, Parent: "latest"}}, box.Items...)
	group := threadFor(box.threads(), originalKey)
	if len(group) != 4 || group[0].Key.UID != 13 || group[1].Key != originalKey {
		t.Fatal("a new reply should remain grouped with previous messages", group)
	}
}

func TestCollapsedThreadCanLoadOlderMail(t *testing.T) {
	box := &Mailbox{
		Account: account.Account{ID: "test"}, Folder: "INBOX", More: true,
		Items: []mail.Summary{
			{UID: 2, Parent: "first", Subject: "Newest reply"},
			{UID: 1, MessageID: "first", Subject: "Original"},
		},
	}
	state := NewState(&mc.Config{}, box)
	pages := 0
	v := NewView(state, Actions{Sync: func(more bool) {
		if !more {
			t.Fatal("expected pagination")
		}
		pages++
	}})
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 360, 600)
	defer tt.Close()
	if err := tt.Click("加载更早邮件"); err != nil || pages != 1 {
		t.Fatal(err, pages, tt.Texts())
	}
	if tt.HasExactText("Original") || !tt.HasExactText("2") {
		t.Fatal("the middle list should show only the thread head", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestThreadReferencesTakePrecedenceOverParent(t *testing.T) {
	box := Mailbox{Items: []mail.Summary{
		{UID: 3, Validity: 1, MessageID: "reply@example.org", Parent: "unrelated@example.org", Thread: mail.ThreadHeaders{References: "root@example.org"}},
		{UID: 2, Validity: 1, MessageID: "unrelated@example.org"},
		{UID: 1, Validity: 1, MessageID: "root@example.org"},
	}}
	groups := box.threads()
	if len(groups) != 2 || len(groups[0]) != 2 || groups[0][1].Key.UID != 1 || groups[1][0].Key.UID != 2 {
		t.Fatal(groups)
	}
}

func TestThreadDisplayOrdersByDateThenUID(t *testing.T) {
	box := Mailbox{Items: []mail.Summary{
		{UID: 4, Parent: "root", Date: time.Unix(30, 0)},
		{UID: 3, Parent: "root", Date: time.Unix(10, 0)},
		{UID: 2, Parent: "root", Date: time.Unix(10, 0)},
		{UID: 1, Parent: "root", Date: time.Unix(20, 0)},
	}}
	groups := box.threads()
	rows := threadRows(groups, func(Key) bool { return true })
	for i, want := range []uint32{4, 2, 3, 1, 4} {
		if rows[i].Key.UID != want {
			t.Fatal("wrong order", i, rows[i].Key)
		}
	}
	if groups[0][0].Key.UID != 4 || !rows[4].LastChild {
		t.Fatal("lost thread head or last row")
	}
}

func TestThreadMultiSelection(t *testing.T) {
	box := &Mailbox{Account: account.Account{ID: "one"}, Folder: "INBOX", Items: []mail.Summary{
		{UID: 3, Validity: 1, Parent: "first", Subject: "Re: Planning"},
		{UID: 2, Validity: 1, MessageID: "first", Subject: "Planning"},
		{UID: 1, Validity: 1, Subject: "Other"},
	}}
	st := NewState(&mc.Config{}, box)
	var got []Key
	v := NewView(st, Actions{MarkMany: func(ks []Key, seen bool, done func()) {
		if !seen {
			t.Fatal("unexpected mark action")
		}
		got = ks
		done()
	}})
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 360, 600)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("选择")
	click("选择会话 Re: Planning")
	click("展开线程")
	if !tt.HasText("已选 2 封") {
		t.Fatal(tt.Texts())
	}
	click("选择邮件 Planning")
	if !tt.HasText("已选 1 封") {
		t.Fatal(tt.Texts())
	}
	click("收起线程")
	click("选择邮件 Other")
	click("批量标为已读")
	if len(got) != 2 || !slices.Contains(got, box.Key(box.Items[0])) || !slices.Contains(got, box.Key(box.Items[2])) || st.Chosen.Peek() != (Key{}) || !tt.HasText("选择") {
		t.Fatal(got, st.Chosen.Peek(), tt.Texts())
	}
	click("选择")
	click("选择邮件 Other")
	st.Search.Set(&SearchView{Query: "Other", Items: box.Items[2:]})
	tt.Frame()
	if tt.HasText("已选 1 封") || tt.HasText("选择邮件 Other") {
		t.Fatal(tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
