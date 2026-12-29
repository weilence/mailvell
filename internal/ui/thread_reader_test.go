package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestThreadSwitchOpensTargetBeforeBodyArrives(t *testing.T) {
	ac := mc.Account{ID: "one"}
	box := &Mailbox{Account: ac, Folder: "INBOX"}
	for i := 12; i >= 1; i-- {
		box.Items = append(box.Items, mc.Summary{UID: imap.UID(i), Validity: 1, Date: time.Unix(int64(i), 0), Subject: fmt.Sprintf("A%d", i), From: "Ada", Parent: "a", Seen: i < 10 || i == 11})
	}
	for i := 2; i >= 1; i-- {
		box.Items = append(box.Items, mc.Summary{UID: imap.UID(i + 20), Validity: 1, Date: time.Unix(int64(i), 0), Subject: fmt.Sprintf("B%d", i), From: "Ben", Parent: "b", Seen: true})
	}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	var deliver func(Key, *mc.Message, error)
	v := NewView(state, Actions{LoadThread: func(_ context.Context, _ []Key, done func(Key, *mc.Message, error)) { deliver = done }})
	tt := ui.NewTester(func() {
		groups := v.threadGroups()
		jump := ui.NewSignal[*Key](nil)
		ui.Row().Style(full).Children(func() {
			ui.Column().Style(s.Width(360), s.Height(s.Fill)).Children(func() { v.messageList(groups, jump) })
			ui.Column().Style(grow, s.Height(s.Fill)).Children(func() { v.reader(groups, jump) })
		})
	}, 1000, 460)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	check := func(subject string, uid uint32) ui.Rect {
		t.Helper()
		header, ok := tt.AccessNamed("收起邮件 " + subject)
		if !ok || header.Offscreen || state.Chosen.Peek().UID != uid {
			t.Fatal("wrong initial selection", subject, header.Bounds, state.Chosen.Peek(), tt.Texts())
		}
		for _, item := range tt.AccessAll() {
			if strings.HasPrefix(item.Name, "收起邮件 ") && item.Name != "收起邮件 "+subject && !(subject == "A10" && item.Name == "收起邮件 A12") {
				t.Fatal("unexpected extra open card", item.Name)
			}
		}
		return header.Bounds
	}
	const a, b = "Ada A12，线程 12 封，2 封未读", "Ben B2，线程 2 封，0 封未读"
	click(a)
	before := check("A10", 10)
	const loading = "正在读取正文…"
	tt.Advance(100 * time.Millisecond)
	if tt.HasText(loading) {
		t.Fatal("loading notice flashed before fast delivery")
	}
	area, _ := tt.Find("线程邮件")
	if math.Abs(float64(before.Y-area.Y)) > 2 {
		t.Fatal("first unread should be aligned at top while loading", before, area)
	}
	deliver(box.Key(box.Items[0]), &mc.Message{Summary: box.Items[0], Body: "Later"}, nil)
	deliver(state.Chosen.Peek(), &mc.Message{Summary: box.Items[2], Body: strings.Repeat("Content\n", 60)}, nil)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.HasText(loading) {
		t.Fatal("late notice replaced delivered body")
	}
	if after := check("A10", 10); after != before {
		t.Fatal("body arrival moved header", before, after)
	}
	click(b)
	bHeader := check("B2", 22)
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(loading) || check("B2", 22) != bHeader {
		t.Fatal("slow read should show notice without moving header")
	}
	click("展开邮件 B1")
	click(a)
	check("A10", 10)
	tt.Advance(100 * time.Millisecond)
	if tt.HasText(loading) {
		t.Fatal("old notice carried over to new thread")
	}
	click(b)
	check("B1", 21)
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestThreadDisplayOrdersByDateThenUID(t *testing.T) {
	box := Mailbox{Items: []mc.Summary{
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
