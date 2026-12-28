package ui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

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
	if tt.HasExactText("Original") || !tt.HasExactText("2 封") {
		t.Fatal("the middle list should show only the conversation head", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
