package ui

import (
	"context"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestReaderLayoutPreview(t *testing.T) {
	ac := mc.Account{ID: "preview", Email: "developer@example.org"}
	date := time.Date(2026, 12, 28, 14, 30, 0, 0, time.Local)
	latest := mc.Summary{UID: 3, Validity: 1, Subject: "Release planning", From: "Ada Chen <ada@example.org>", To: "Project Team <dev@example.org>", Date: date, Seen: true, MessageID: "latest", Parent: "root", Cached: true}
	earlier := mc.Summary{UID: 2, Validity: 1, Subject: "Re: Release planning", From: "Grace Lin <grace@example.org>", To: "dev@example.org", Date: date.Add(-24 * time.Hour), MessageID: "earlier", Parent: "root", Preview: "The draft is ready for review.", Seen: true, Cached: true}
	first := mc.Summary{UID: 1, Validity: 1, Subject: "Initial release plan", From: "Alex Wang <alex@example.org>", To: "dev@example.org", Date: date.Add(-48 * time.Hour), MessageID: "root", Preview: "Let's agree on the first release.", Seen: true, Cached: true}
	message := &mc.Message{Summary: latest, Body: "Hi everyone,\n\nI've updated the release plan based on our discussion. The first milestone will focus on stability and a clean public API.\n\nPlease review the attached draft and share any feedback before our next meeting.\n\nThanks,\nAda", Attachments: []mc.Attachment{{Name: "release-plan.xlsx", Data: make([]byte, 24576)}}}
	for _, tc := range []struct {
		name         string
		thread, dark bool
	}{{"single-light", false, false}, {"thread-light", true, false}, {"thread-dark", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			box := &Mailbox{Account: ac, Folder: "INBOX", Folders: []mc.Folder{{Name: "INBOX", Selectable: true}, {Name: "Archive", Selectable: true}}, Items: []mc.Summary{latest}}
			if tc.thread {
				box.Items = append(box.Items, earlier, first)
			}
			state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
			state.Chosen.Set(box.Key(latest))
			state.Message.Set(message)
			var moved, responded Key
			var saved string
			v := NewView(state, Actions{
				Move:           func(k Key, _, _ string) { moved = k },
				Respond:        func(k Key, _ *mc.Message, _ string) { responded = k },
				SaveAttachment: func(a mc.Attachment) { saved = a.Name },
				LoadThread: func(_ context.Context, keys []Key, done func(Key, *mc.Message, error)) {
					for _, k := range keys {
						switch k.UID {
						case 3:
							done(k, message, nil)
						case 2:
							done(k, &mc.Message{Summary: earlier, Body: "The draft is ready for review. Earlier body details."}, nil)
						case 1:
							done(k, &mc.Message{Summary: first, Body: strings.Repeat("Let's agree on the first release. Original body details.\n", 20)}, nil)
						}
					}
				},
			})
			jump := ui.NewSignal[*Key](nil)
			tt := ui.NewTesterWith(func() { v.reader(v.threadGroups(), jump) }, 740, 820, ui.TesterOptions{Dark: tc.dark})
			defer tt.Close()
			tt.Frame()
			if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" {
				f, err := os.Create(filepath.Join(dir, tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err, tt.Texts())
				}
			}
			count := 0
			for _, e := range tt.AccessAll() {
				if e.Name == "归档邮件" {
					count++
				}
			}
			if tc.thread {
				if count != 0 || tt.HasText("移动到") || tt.HasText("标为未读") {
					t.Fatal("thread must not expose single-message management actions")
				}
			} else {
				if count != 1 {
					t.Fatalf("expected one management toolbar, got %d", count)
				}
				click("归档邮件")
				if moved != box.Key(latest) {
					t.Fatal("toolbar targeted wrong mail")
				}
			}
			if !tc.thread {
				head, ok := tt.Find("邮件头")
				sender, senderOK := tt.Find("发件人信息")
				date, dateOK := tt.Find("发送时间")
				detail, detailOK := tt.Find("详情")
				if !ok || !senderOK || !dateOK || !detailOK || math.Abs(float64(date.X+date.W-detail.X-detail.W)) > 1 {
					t.Fatal("header controls not right aligned", head, sender, date, detail)
				}
				if !tt.HasText("收件人  Project Team <dev@example.org>") {
					t.Fatal("recipient address missing", tt.Texts())
				}
				click("详情")
				headAfter, _ := tt.Find("邮件头")
				senderAfter, _ := tt.Find("发件人信息")
				dateAfter, _ := tt.Find("发送时间")
				detailAfter, _ := tt.Find("收起")
				if headAfter != head || senderAfter != sender || dateAfter != date || detailAfter != detail {
					t.Fatal("opening details moved header", head, headAfter, sender, senderAfter, date, dateAfter, detail, detailAfter)
				}
				if !tt.HasText("Ada Chen <ada@example.org>") || !tt.HasText("Project Team <dev@example.org>") {
					t.Fatal("full header details missing", tt.Texts())
				}
				if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" {
					f, err := os.Create(filepath.Join(dir, "single-details-light.png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, tt.Image())
					f.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				click("收起")
			}
			click("另存为 · release-plan.xlsx")
			if saved != "release-plan.xlsx" {
				t.Fatal("attachment target")
			}
			click("回复")
			if responded != box.Key(latest) {
				t.Fatal("reply target")
			}
			if tc.thread {
				toolbar, ok := tt.Find("线程标题栏")
				if !ok {
					t.Fatal("missing thread title row")
				}
				expand, ok := tt.Find("全部展开")
				subject, foundTitle := tt.Find("Release planning")
				if !ok || !foundTitle || expand.X < subject.X+subject.W || expand.Y < toolbar.Y || expand.Y+expand.H > toolbar.Y+toolbar.H {
					t.Fatal("expand control should live in title row", toolbar, expand)
				}
				if tt.HasText("线程 · 3 封邮件") {
					t.Fatal("redundant count should not appear")
				}
				if !tt.HasText("收件人  Project Team <dev@example.org>") {
					t.Fatal("thread recipient missing", tt.Texts())
				}
				click("详情")
				if !tt.HasText("邮件详情") {
					t.Fatal("thread header details missing", tt.Texts())
				}
				click("收起")
				menu, ok := tt.Find("邮件操作 Re: Release planning")
				area, found := tt.Find("线程邮件")
				if !ok || !found || menu.X+menu.W > area.X+area.W-mailScrollbarGutter {
					t.Fatal("row menu must stay clear of scrollbar gutter", menu, area)
				}
				history, ok := tt.Find("展开邮件 Re: Release planning")
				if !ok {
					t.Fatal("missing historical header")
				}
				// Sample the shared background inside each side of the same row.
				leftX, rightX, sampleY := int(history.X+8), int(menu.X+8), int(menu.Y+5)
				tt.MoveTo(ui.Point{X: 5, Y: 5})
				idle := tt.Image().RGBAAt(leftX, sampleY)
				checkBackground := func(phase string) {
					t.Helper()
					img := tt.Image()
					left, right := img.RGBAAt(leftX, sampleY), img.RGBAAt(rightX, sampleY)
					if left != right || left == idle {
						t.Fatalf("%s should highlight the whole row: left=%v right=%v idle=%v", phase, left, right, idle)
					}
				}
				tt.MoveTo(history.Center())
				checkBackground("hover header")
				tt.Press(history.Center(), 0)
				checkBackground("press header")
				tt.Release(ui.Point{X: 5, Y: 5})
				tt.MoveTo(menu.Center())
				checkBackground("hover menu")
				tt.MoveTo(ui.Point{X: 5, Y: 5})
				for _, textSize := range []string{TextSizeStandard, TextSizeLarge, TextSizeLargest} {
					state.TextSize.Set(textSize)
					tt.Frame()
					expanded, ok := tt.Find("收起邮件 Release planning")
					if !ok {
						t.Fatal("missing expanded header")
					}
					click("收起邮件 Release planning")
					collapsed, ok := tt.Find("展开邮件 Release planning")
					if !ok || collapsed != expanded {
						t.Fatalf("thread header height differs at %s: expanded=%v collapsed=%v", textSize, expanded, collapsed)
					}
					click("展开邮件 Release planning")
				}
				state.TextSize.Set(TextSizeStandard)
				tt.Frame()
				tt.SetSystemMenus(true)
				click("邮件操作 Re: Release planning")
				if err := tt.ChooseMenuItem("归档邮件"); err != nil {
					t.Fatal(err, tt.Menu())
				}
				if moved != box.Key(earlier) || state.Chosen.Peek() != box.Key(latest) {
					t.Fatal("row menu must affect only its own mail")
				}
				tt.SetSystemMenus(false)
				if _, ok := tt.AccessNamed("展开邮件 Re: Release planning"); !ok {
					t.Fatal("historical mail not collapsed", tt.Texts())
				}
				header, ok := tt.Find("展开邮件 Initial release plan")
				if !ok {
					t.Fatal("missing oldest mail header")
				}
				click("全部展开")
				area, ok = tt.Find("线程邮件")
				if !ok {
					t.Fatal("missing scroll area")
				}
				point := ui.Point{X: area.X + area.W/2, Y: area.Y + area.H/2}
				tt.Scroll(point, 0, 500)
				tt.Frame()
				after, ok := tt.AccessNamed("收起邮件 Initial release plan")
				if ok && !after.Offscreen && after.Bounds.Y >= header.Y {
					t.Fatal("mail heading should scroll out naturally", header, after.Bounds)
				}
				if state.Chosen.Peek() != box.Key(latest) {
					t.Fatal("scroll changed selection")
				}
				tt.Scroll(point, 0, -2000)
				tt.Frame()
				if _, ok := tt.AccessNamed("收起邮件 Re: Release planning"); !ok {
					t.Fatal("expand all failed")
				}
				click("全部收起")
				if _, ok := tt.AccessNamed("展开邮件 Re: Release planning"); !ok {
					t.Fatal("collapse all failed")
				}
				state.Chosen.Set(box.Key(earlier))
				k := box.Key(earlier)
				jump.Set(&k)
				tt.Frame()
				if _, ok := tt.AccessNamed("收起邮件 Re: Release planning"); !ok {
					t.Fatal("selection should open the mail", tt.Texts())
				}
				click("回复")
				if responded != box.Key(earlier) {
					t.Fatal("historical reply target")
				}
			}
			if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
				t.Fatal(tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

func TestMailListScrollbarGutter(t *testing.T) {
	box := &Mailbox{Account: mc.Account{ID: "preview"}, Folder: "INBOX"}
	for i := 0; i < 30; i++ {
		box.Items = append(box.Items, mc.Summary{UID: imap.UID(i + 1), Subject: fmt.Sprintf("Message %d", i+1), From: "sender@example.org"})
	}
	state := NewState(&mc.Config{}, box)
	v := NewView(state, Actions{})
	tt := ui.NewTester(func() { v.messageList(v.threadGroups(), nil) }, 360, 500)
	defer tt.Close()
	if tt.HasText("已加载 30 封") {
		t.Fatal("normal mail list must not show its loaded-count footer")
	}
	list, ok := tt.Find("邮件列表")
	row, found := tt.AccessNamed("sender@example.org Message 1")
	if !ok || !found || row.Bounds.W <= 0 || row.Bounds.X+row.Bounds.W > list.X+list.W-mailScrollbarGutter+1 {
		t.Fatal("mail list rows should clear the scrollbar track", list, row.Bounds, tt.Texts())
	}
}

func TestHTMLBodyFallbackAndPrivacySettings(t *testing.T) {
	ac := mc.Account{ID: "test", Email: "owner@example.org"}
	rule := mc.ImageSender{AccountID: ac.ID, Address: "sender@example.org"}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}, ImageSenders: []mc.ImageSender{rule}}, &Mailbox{Account: ac})
	v := NewView(state, Actions{SetImageSender: func(id, from string, allow bool) {
		if id != ac.ID || from != rule.Address || allow {
			t.Fatal("wrong privacy action", id, from, allow)
		}
		c := *state.Config.Peek()
		c.ImageSenders = nil
		state.Config.Set(&c)
	}})
	tt := ui.NewTester(func() {
		v.htmlPreview(Key{Box: ac.ID}, &mc.Message{Body: "Plain fallback", HTML: "<b>Rich</b>"}, ui.NewSignal(false))
	}, 600, 300)
	defer tt.Close()
	if tt.HasExactText("显示纯文本") || tt.HasExactText("显示 HTML") || !tt.HasText("Plain fallback") {
		t.Fatal(tt.Texts())
	}
	st := ui.NewTester(v.settings, 920, 720)
	defer st.Close()
	if err := st.Click("邮件隐私"); err != nil || !st.HasText(rule.Address) {
		t.Fatal(err, st.Texts())
	}
	if err := st.Click("移除 " + rule.Address); err != nil || len(state.Config.Peek().ImageSenders) != 0 {
		t.Fatal(err, st.Texts())
	}
}

func TestRemotePicturesNotice(t *testing.T) {
	ac := mc.Account{ID: "preview", Email: "owner@example.org"}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, &Mailbox{Account: ac})
	m := mc.Summary{From: "Ada Chen <ada@example.org>", To: "Project Team <dev@example.org>", Subject: "Release planning", Date: time.Date(2026, 12, 28, 14, 30, 0, 0, time.Local)}
	visible, trusted := ui.NewSignal(true), ui.NewSignal(false)
	var loaded bool
	v := NewView(state, Actions{SetImageSender: func(id, from string, allow bool) {
		if id != "preview" || from != m.From || !allow {
			t.Fatal("wrong sender authorization")
		}
		trusted.Set(true)
	}})
	for _, dark := range []bool{false, true} {
		visible.Set(true)

		trusted.Set(false)
		loaded = false
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(wide).Children(func() {
				v.singleMessageHeader(m)
				ui.Show(func() bool { return visible.Get() && !trusted.Get() }, func() { v.remotePicturesNotice(Key{Box: ac.ID}, m.From, func() { loaded = true }) })
				ui.Text("HTML 正文").Style(wide)
			})
		}, 740, 360, ui.TesterOptions{Dark: dark})
		bar, ok := tt.Find("远程图片提示")
		head, h := tt.Find("邮件头")
		body, b := tt.Find("HTML 正文")
		if !ok || !h || !b || bar.Y < head.Y+head.H || bar.Y+bar.H > body.Y {
			t.Fatal("privacy notice must be between header and body", head, bar, body, tt.Texts())
		}
		if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" {
			name := "remote-notice-light.png"
			if dark {
				name = "remote-notice-dark.png"
			}
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := tt.Click("加载图片"); err != nil || !loaded {
			t.Fatal(err, tt.Texts())
		}

		tt.Frame()
		if err := tt.Click("始终允许此发件人"); err != nil || !trusted.Peek() || tt.HasText("始终允许此发件人") {
			t.Fatal(err, tt.Texts())
		}
		visible.Set(false)
		tt.Frame()
		if tt.HasText("远程图片未加载") {
			t.Fatal("notice must vanish after images are loaded")
		}
		tt.Close()
	}
}

func TestNetworkProxySettings(t *testing.T) {
	state := NewState(&mc.Config{}, &Mailbox{})
	var saved mc.ImageProxySettings
	v := NewView(state, Actions{SaveImageProxy: func(p mc.ImageProxySettings, note *ui.Signal[string]) { saved = p; note.Set("已保存") }})
	tt := ui.NewTester(v.settings, 920, 720)
	defer tt.Close()
	click := func(name string) {
		t.Helper()
		if e := tt.Click(name); e != nil {
			t.Fatal(e, tt.Texts())
		}
	}
	click("网络与代理")
	if !tt.HasText("使用系统代理") || tt.HasText("代理地址") {
		t.Fatal(tt.Texts())
	}
	click("代理模式")
	click("手动配置代理")
	click("代理地址")
	tt.Type("http://127.0.0.1:7897")
	click("保存代理设置")
	if saved.Mode != mc.ImageProxyManual || saved.URL != "http://127.0.0.1:7897" || !tt.HasText("已保存") {
		t.Fatal(saved, tt.Texts())
	}
}

func TestHTMLPermissionFollowsCachedMessage(t *testing.T) {
	ac := mc.Account{ID: "one"}
	original := Key{Box: ac.ID, Folder: "INBOX", Validity: 10, UID: 1}
	selected := ui.NewSignal(original)
	var allowed bool
	var saved Key
	actions := Actions{NewHTMLView: func(a bool, _ mc.ImageProxySettings) (*mygo.WebView, error) { allowed = a; return nil, nil }}
	actions.GrantImages = func(k Key) { saved = k }
	open := func() *ui.Tester {
		v := NewView(NewState(&mc.Config{Accounts: []mc.Account{ac}}, &Mailbox{Account: ac}), actions)
		return ui.NewTester(func() {
			ui.DynamicOn(selected.Get, func(k Key) {
				v.htmlPreview(k, &mc.Message{RemoteImagesAllowed: saved == k, Summary: mc.Summary{UID: imap.UID(k.UID), Validity: k.Validity, From: "a@example.org"}, HTML: "<style>body{background:url(https://example.org/img)}</style>"}, ui.NewSignal(false))
			})
		}, 620, 300)
	}
	tt := open()
	defer tt.Close()
	if allowed || tt.Click("加载图片") != nil || !allowed || tt.HasText("远程图片未加载") {
		t.Fatal("single message permission", tt.Texts())
	}
	for _, other := range []Key{
		{Box: ac.ID, Folder: "INBOX", Validity: 10, UID: 2},
		{Box: ac.ID, Folder: "INBOX", Validity: 11, UID: 1},
		{Box: ac.ID, Folder: "Archive", Validity: 10, UID: 1},
		{Box: "two", Folder: "INBOX", Validity: 10, UID: 1},
	} {
		selected.Set(other)
		tt.Frame()
		if allowed || !tt.HasText("远程图片未加载") {
			t.Fatal("permission crossed messages", other)
		}
		selected.Set(original)
		tt.Frame()
		if !allowed || tt.HasText("远程图片未加载") {
			t.Fatal("permission lost on return from", other)
		}
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
	restarted := open()
	defer restarted.Close()
	if !allowed || restarted.HasText("远程图片未加载") {
		t.Fatal("single message permission lost on restart")
	}
}

func TestSingleMessageLoadingNotice(t *testing.T) {
	ac := mc.Account{ID: "one"}
	item := mc.Summary{UID: 1, Validity: 1, Subject: "Single"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{item}}
	state := NewState(&mc.Config{Accounts: []mc.Account{ac}}, box)
	state.Chosen.Set(box.Key(item))
	state.StatusKind.Set(StatusReading)
	v := NewView(state, Actions{})
	tt := ui.NewTester(func() { v.reader(v.threadGroups(), ui.NewSignal[*Key](nil)) }, 640, 540)
	defer tt.Close()
	const loading = "正在读取正文…"
	tt.Advance(100 * time.Millisecond)
	if tt.HasText(loading) {
		t.Fatal("fast read flashed a notice")
	}
	state.Message.Set(&mc.Message{Summary: item, Body: "Cached body"})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.HasText(loading) || !tt.HasText("Cached body") {
		t.Fatal(tt.Texts())
	}
	state.Message.Set(nil)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(loading) {
		t.Fatal("slow read has no feedback", tt.Texts())
	}
	state.StatusKind.Set(StatusPlain)
	tt.Frame()
	if tt.HasText(loading) || !tt.HasText("读取正文") {
		t.Fatal("retry unavailable", tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
