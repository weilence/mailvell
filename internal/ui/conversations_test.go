package ui

import (
	"image/color"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestConversationListUsesContinuousTintAndConsistentSelection(t *testing.T) {
	box := &Mailbox{
		Account: mc.Account{ID: "test"}, Folder: "INBOX",
		Items: []mc.Summary{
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
			tt := ui.NewTesterWith(func() { v.messageList(v.conversationGroups(), nil) }, 360, 500, ui.TesterOptions{Dark: theme.dark})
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
				return tt.Image().RGBAAt(int(r.X)+2, int(r.Y+r.H/2))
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

			const head, child, other = "Ada Re: Planning，会话 2 封，2 封未读", "Ada Planning", "Grace Unrelated"
			sender, subject, button := rect("Ada"), rect("Re: Planning"), rect("展开会话")
			subjectMid := subject.Y + subject.H/2
			if button.Y < sender.Y+sender.H || subjectMid < button.Y || subjectMid > button.Y+button.H ||
				button.X < subject.X+subject.W {
				t.Fatal("the disclosure should sit to the right of the subject, below the sender")
			}
			plain := background(other)

			if background(head) != plain || !countHasColor(func(c color.RGBA) bool { return int(c.B)-int(c.R) > 65 }) {
				t.Fatal("collapsed conversation should show the blue count on the regular list background")
			}
			click("展开会话")
			tint := background(head)
			if tint == plain || background(child) != tint || background(other) != plain {
				t.Fatal("expanded header and children should share one tint")
			}
			for _, label := range []string{child, other} {
				r := rect(label)
				img := tt.Image()
				x, y := int(r.X+r.W/2), int(r.Y)
				if img.RGBAAt(x, y) == img.RGBAAt(x, y+2) {
					t.Fatal("missing divider before", label)
				}
			}
			click(head)
			selected := background(head)
			if selected == tint || !countHasColor(func(c color.RGBA) bool { return c.R >= 225 && c.G >= 225 && c.B >= 225 }) {
				t.Fatal("selected conversation should show a light count over the selection")
			}
			click(child)
			if background(child) != selected || background(head) != tint {
				t.Fatal("selecting a child should preserve its conversation tint and use the same selection color")
			}
			click(other)
			if background(other) != selected || background(child) != tint {
				t.Fatal("selecting a standalone mail should use the same selection color")
			}
			click("收起会话")
			if _, visible := tt.Find(child); visible || background(head) != plain {
				t.Fatal("closing an unselected conversation should remove the tint and its child rows")
			}
			if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
				t.Fatal(tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

func TestConversationsGroupRepliesWithoutUsingSubject(t *testing.T) {
	box := Mailbox{Items: []mc.Summary{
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
	groups := box.conversations()
	want := [][]uint32{{12, 10, 9}, {11}, {8, 7}, {6}, {5}, {4}, {3, 2}, {1}}
	if len(groups) != len(want) {
		t.Fatalf("expected %d conversations, got %d", len(want), len(groups))
	}
	for i, group := range groups {
		var ids []uint32
		for _, row := range group {
			ids = append(ids, row.Key.UID)
		}
		if !slices.Equal(ids, want[i]) {
			t.Errorf("conversation %d: %v, want %v", i, ids, want[i])
		}
	}
	if header := groups[0][0]; header.Unread != 2 || len(header.Members) != 3 {
		t.Fatal(header)
	}
	originalKey := box.Key(box.Items[0])
	box.Items = append([]mc.Summary{{UID: 13, Validity: 1, Parent: "latest"}}, box.Items...)
	group := conversationFor(box.conversations(), originalKey)
	if len(group) != 4 || group[0].Key.UID != 13 || group[1].Key != originalKey {
		t.Fatal("a new reply should remain grouped with previous messages", group)
	}
}

func TestCollapsedConversationCanLoadOlderMail(t *testing.T) {
	box := &Mailbox{
		Account: mc.Account{ID: "test"}, Folder: "INBOX", More: true,
		Items: []mc.Summary{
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
	tt := ui.NewTester(func() { v.messageList(v.conversationGroups(), nil) }, 360, 600)
	defer tt.Close()
	if err := tt.Click("加载更早邮件"); err != nil || pages != 1 {
		t.Fatal(err, pages, tt.Texts())
	}
	if tt.HasExactText("Original") || !tt.HasExactText("2") {
		t.Fatal("the middle list should show only the conversation head", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
