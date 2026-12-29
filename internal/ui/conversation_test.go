package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestConversationReader(t *testing.T) {
	ac := mc.Account{ID: "one"}
	first := mc.Summary{UID: 1, Validity: 5, Subject: "First", From: "Ada <ada@example.org>", Seen: true, MessageID: "a"}
	reply := mc.Summary{UID: 2, Validity: 5, Subject: "Reply", From: "Grace <grace@example.org>", Parent: "a"}
	single := mc.Summary{UID: 3, Validity: 5, Subject: "Other"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{reply, first, single}}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	k := box.Key(reply)
	state.Chosen.Set(k)
	msg := func(r mc.Summary) *mc.Message {
		return &mc.Message{Summary: r, HTML: `<style>body{background:url(https://example.org/pixel)}</style><a href="https://example.org/read">Read</a>`, Raw: []byte("secret"), Attachments: []mc.Attachment{{Name: "file", Data: []byte("secret")}}}
	}
	state.Message.Set(msg(reply))
	var grant, respond Key
	var saved, opened string
	var pending func(Key, *mc.Message, error)
	var loading context.Context
	v := NewView(state, Actions{
		GrantImages:    func(k Key) { grant = k },
		Respond:        func(k Key, _ *mc.Message, _ string) { respond = k },
		SaveAttachment: func(a mc.Attachment) { saved = a.Name },
		LoadThread: func(ctx context.Context, keys []Key, done func(Key, *mc.Message, error)) {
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
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if len(snap.Items) != 2 || snap.Items[0].Open || !snap.Items[1].Open || pending != nil {
		t.Fatal("wrong initial expansion")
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
		if !r.Body.Sender || r.Body.Notice != "远程图片未加载" || !strings.Contains(r.Body.HTML, "img-src data:;") {
			t.Fatal("missing per-message protection")
		}
	}
	data, _ := json.Marshal(patch)
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "c2VjcmV0") {
		t.Fatal("raw bytes passed to web page")
	}
	action("images", 0)
	next, _, _ := snap.patch(prev)
	if grant != k || len(next.Cards) != 1 || next.Cards[0].ID != id || !strings.Contains(next.Cards[0].Body.HTML, "img-src data: http: https:") {
		t.Fatal("policy change leaked or rebuilt sibling")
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
	if saved != "file" || opened != "https://example.org/read" || respond != k {
		t.Fatal("wrong command target")
	}
	state.Chosen.Set(box.Key(single))
	state.Message.Set(&mc.Message{Summary: single, Body: "Hi\n> reply\nhttps://example.org"})
	tt.Frame()
	if loading.Err() == nil || len(snap.Items) != 1 || snap.Items[0].Allow {
		t.Fatal("thread lifetime or permission leak")
	}
	click("送达")
	saved = ""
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
	ac := mc.Account{ID: "one"}
	first := mc.Summary{UID: 1, Validity: 5, Subject: "First", MessageID: "a", Seen: true}
	reply := mc.Summary{UID: 2, Validity: 5, Subject: "Reply", Parent: "a"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{reply, first}}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	state.Chosen.Set(box.Key(reply))
	state.Message.Set(&mc.Message{Summary: reply})
	var replied, moved Key
	v := NewView(state, Actions{
		Respond: func(k Key, _ *mc.Message, _ string) { replied = k },
		Move:    func(k Key, _, _ string) { moved = k },
	})
	c := newConversation(v)
	var last readerSnapshot
	c.send = func(s readerSnapshot) { last = s }
	tt := ui.NewTester(func() {
		pane := ui.Column().Style(full)
		pane.Children(func() {
			rows := v.conversationRows(v.threadGroups())
			v.conversationHeader(pane.Size(), rows, c)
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
	click("回复")
	click("全部收起")
	if replied != box.Key(reply) || last.Items[1].Open {
		t.Fatal("incorrect initial action")
	}
	state.Chosen.Set(box.Key(first))
	state.Message.Set(&mc.Message{Summary: first})
	tt.Frame()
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
