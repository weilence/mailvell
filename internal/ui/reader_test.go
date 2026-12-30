package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestAttachmentPayload(t *testing.T) {
	files := []mail.Attachment{{Name: "a.txt", Data: []byte("abc")}, {Name: "b.txt"}, {Name: "c.txt"}, {Name: "d.txt"}}
	for n := 1; n <= len(files); n++ {
		body, _ := renderBody(readerItem{Message: &mail.Message{Attachments: files[:n]}}, false)
		if len(body.Files) != n || body.Files[n-1].Index != n-1 || n > 1 && body.Total != "3 B" {
			t.Fatal(body)
		}
	}
}

func TestMailListScrollbarGutter(t *testing.T) {
	box := &Mailbox{Account: account.Account{ID: "preview"}, Folder: "INBOX"}
	for i := 0; i < 30; i++ {
		box.Items = append(box.Items, mail.Summary{UID: mail.LocalID(i + 1), Subject: fmt.Sprintf("Message %d", i+1), From: "sender@example.org"})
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

func TestUnavailableReaderRetriesOncePerRequest(t *testing.T) {
	ac := account.Account{ID: "test"}
	row := mail.Summary{UID: 1, Validity: 1, Subject: "HTML"}
	box := &Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{row}}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}}, box)
	state.Chosen.Set(box.Key(row))
	state.Message.Set(&mail.Message{Summary: row, Body: "Plain fallback", HTML: "<b>Rich</b>"})
	attempts := 0
	v := NewView(state, Actions{
		NewReaderView: func() (*mygo.WebView, error) {
			attempts++
			return nil, fmt.Errorf("no window")
		},
		SelectionChanged: func(Key, Key) { t.Fatal("must not mark read while unavailable") },
	})
	tt := ui.NewTester(v.Root, 1280, 820)
	defer tt.Close()
	for _, want := range []int{2, 4} {
		if want == 4 {
			if err := tt.Click("重试阅读器"); err != nil {
				t.Fatal(err)
			}
		}
		for range 5 {
			tt.Frame()
		}
		if attempts != want || !tt.HasText("邮件阅读器暂时不可用") || tt.HasText("Plain fallback") {
			t.Fatal(attempts, tt.Texts())
		}
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestHTMLBodyFallbackAndPrivacySettings(t *testing.T) {
	ac := account.Account{ID: "test", Email: "owner@example.org"}
	rule := mc.ImageSender{AccountID: ac.ID, Address: "sender@example.org"}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}, ImageSenders: []mc.ImageSender{rule}}, &Mailbox{Account: ac})
	v := NewView(state, Actions{SetImageSender: func(id, from string, allow bool) {
		if id != ac.ID || from != rule.Address || allow {
			t.Fatal("wrong privacy action", id, from, allow)
		}
		c := *state.Config.Peek()
		c.ImageSenders = nil
		state.Config.Set(&c)
	}})
	body, _ := renderBody(readerItem{Plain: true, Message: &mail.Message{Body: "Plain fallback", HTML: "<b>Rich</b>"}}, false)
	if body.HTML != "" || body.Notice == "" || len(body.Plain) != 1 || body.Plain[0].Runs[0].Text != "Plain fallback" {
		t.Fatal(body)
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
	if !tt.HasText("使用系统 HTTP 代理设置。自动配置脚本不受支持。") || !tt.HasText("使用系统代理") || tt.HasText("代理地址") {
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
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestImageModeSettings(t *testing.T) {
	ac := account.Account{ID: "one", Email: "one@example.org"}
	state := NewState(&mc.Config{Accounts: []account.Account{ac, {ID: "two", Email: "two@example.org"}}}, &Mailbox{Account: ac})
	v := NewView(state, Actions{SaveImageMode: func(id, mode string, external mc.ExternalResources, note *ui.Signal[string]) {
		c := *state.Config.Peek()
		c.External = map[string]mc.ExternalResources{id: external}
		c.ImageModes = map[string]string{id: mode}
		state.Config.Set(&c)
		note.Set("已保存")
	}})
	tt := ui.NewTester(v.settings, 920, 720)
	defer tt.Close()
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err, tt.Texts())
		}
	}
	click("邮件隐私")
	click("允许外部样式表 " + ac.Email)
	click("允许远程字体 " + ac.Email)
	click("保存远程图片模式 " + ac.Email)
	if x := state.Config.Peek().External[ac.ID]; !x.Styles || !x.Fonts {
		t.Fatal(x)
	}
	click("远程图片模式 two@example.org")
	click("智能加载")
	for _, mode := range []string{mc.ImageSmart, mc.ImageAll, mc.ImageStrict} {
		click("远程图片模式 " + ac.Email)
		click(imageModeName(mode))
		if state.Config.Peek().ImageMode(ac.ID) == mode {
			t.Fatal("changed before save")
		}
		click("保存远程图片模式 " + ac.Email)
		if state.Config.Peek().ImageMode(ac.ID) != mode || !tt.HasText("已保存") {
			t.Fatal(mode, tt.Texts())
		}
	}
	if state.Config.Peek().ImageMode("two") != mc.ImageStrict {
		t.Fatal("other account changed")
	}
	click("保存远程图片模式 two@example.org")
	if state.Config.Peek().ImageMode("two") != mc.ImageSmart {
		t.Fatal("draft lost")
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) > 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestTrackerSourceSettings(t *testing.T) {
	ac := account.Account{ID: "one", Email: "one@example.org"}
	rule := mc.TrackerSource{AccountID: ac.ID, Sender: "sender@example.org", Host: "images.example.org"}
	state := NewState(&mc.Config{Accounts: []account.Account{ac}, TrackerSources: []mc.TrackerSource{rule}}, &Mailbox{Account: ac})
	v := NewView(state, Actions{SetTrackerSource: func(r mc.TrackerSource, allow bool) {
		if allow || r != rule {
			t.Fatal(r)
		}
		next := *state.Config.Peek()
		next.TrackerSources = nil
		state.Config.Set(&next)
	}})
	tt := ui.NewTester(v.settings, 920, 720)
	defer tt.Close()
	if err := tt.Click("邮件隐私"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("移除跟踪来源 " + ac.Email + " " + rule.Sender + " " + rule.Host); err != nil || len(state.Config.Peek().TrackerSources) != 0 {
		t.Fatal(err, tt.Texts())
	}
	if len(tt.Untracked())+len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}
