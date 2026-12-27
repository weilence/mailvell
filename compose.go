package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// reply builds the initial draft of a reply, reply-all or forward. The
// original message stays in the inbox view for inline replies.
func reply(s mc.Summary, body, mode string, c mc.Config) mc.Draft {
	d := mc.Draft{Subject: s.Subject, Body: "\n\n" + s.Date.Local().Format("2006-01-02 15:04") + "  " + s.From + " 写道：\n> " + strings.ReplaceAll(body, "\n", "\n> ")}
	if mode == "转发" {
		d.Subject = "Fwd: " + s.Subject
		return d
	}
	d.InReplyTo = s.MessageID
	d.To = s.ReplyTo
	if d.To == "" {
		d.To = s.From
	}
	if !strings.HasPrefix(strings.ToLower(d.Subject), "re:") {
		d.Subject = "Re: " + d.Subject
	}
	if mode == "全部回复" {
		skip := map[string]bool{}
		for _, a := range c.Accounts {
			skip[strings.ToLower(a.Email)] = true
		}
		for _, i := range c.Identities {
			skip[strings.ToLower(i.Email)] = true
		}
		var cc []string
		for j, line := range []string{d.To, s.To, s.Cc} {
			list, _ := mail.ParseAddressList(line)
			for _, addr := range list {
				k := strings.ToLower(addr.Address)
				if j > 0 && !skip[k] {
					cc = append(cc, addr.String())
				}
				skip[k] = true
			}
		}
		d.Cc = strings.Join(cc, ", ")
	}
	return d
}

func readFile(path string) (mc.Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return mc.Attachment{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, mailcache.MaxDraftAttachmentBytes+1))
	if len(data) > mailcache.MaxDraftAttachmentBytes {
		return mc.Attachment{}, fmt.Errorf("附件超过 18 MiB")
	}
	return mc.Attachment{Name: filepath.Base(path), Data: data}, err
}

func senderChoices(cfg mc.Config, ac mc.Account, replyTo *mc.Summary) ([]mc.Identity, int) {
	senders := cfg.Senders(ac)
	if replyTo != nil {
		for _, line := range []string{replyTo.To, replyTo.Cc} {
			list, _ := mail.ParseAddressList(line)
			for _, addr := range list {
				for j, i := range senders {
					if strings.EqualFold(i.Email, addr.Address) {
						return senders, j
					}
				}
			}
		}
	}
	return senders, 0
}

// senderLabels shows each sender's name and address. Senders sharing an
// address are told apart by their SMTP host, then by an ordinal.
func senderLabels(senders []mc.Identity) []string {
	counts := map[string]int{}
	for _, i := range senders {
		counts[strings.ToLower(i.Email)]++
	}
	labels := make([]string, len(senders))
	used := map[string]int{}
	for j, i := range senders {
		label := i.Email
		if i.Name != "" {
			label = i.Name + " <" + i.Email + ">"
		}
		if counts[strings.ToLower(i.Email)] > 1 {
			detail := i.Outgoing.Host
			if detail == "" {
				detail = i.Outgoing.Address()
			}
			if detail != "" && detail != ":" {
				label += "  ·  " + detail
			}
		}
		used[label]++
		if n := used[label]; n > 1 {
			label = fmt.Sprintf("%s  （%d）", label, n)
		}
		labels[j] = label
	}
	return labels
}

type composerValues struct {
	from, to, cc, bcc, subject, body string
}

// composer holds one draft being edited. The account and sender list are
// captured when it opens, so switching mailboxes in the main window can
// never move the draft to another sender or archive mailbox.
type composer struct {
	app             *app
	account         mc.Account
	senders         []mc.Identity
	senderAccounts  []mc.Account
	labels          []string
	mode            string
	inline          bool
	target          key
	inReplyTo       string
	initial         composerValues
	initialFiles    []mc.Attachment
	from            *ui.Signal[string]
	to              *ui.Signal[string]
	cc              *ui.Signal[string]
	bcc             *ui.Signal[string]
	subject         *ui.Signal[string]
	body            *ui.Signal[string]
	ccOpen          *ui.Signal[bool]
	attachments     *ui.Signal[*[]mc.Attachment]
	sending         *ui.Signal[bool]
	failure         *ui.Signal[string]
	confirming      *ui.Signal[bool]
	saveError       *ui.Signal[string]
	recoveryInfo    *ui.Signal[string]
	allowClose      bool
	closed          bool
	recovered       bool
	finished        bool
	originInline    bool
	draftID         string
	identityWarning string
	origin          draftOrigin
	ctx             *ui.Context
	saveTimer       func()
	saveVersion     int
	queuedVersion   int
	savedVersion    int
	window          *mygo.Window
}

func (a *app) buildComposer(ac mc.Account, senders []mc.Identity, selected int, mode string, d mc.Draft, files []mc.Attachment, inline bool, target key) *composer {
	accounts := make([]mc.Account, len(senders))
	for j := range accounts {
		accounts[j] = ac
	}
	return a.newComposer(ac, senders, accounts, selected, mode, d, files, inline, target)
}

func (a *app) newComposer(ac mc.Account, senders []mc.Identity, senderAccounts []mc.Account, selected int, mode string, d mc.Draft, files []mc.Attachment, inline bool, target key) *composer {
	labels := senderLabels(senders)
	if selected < 0 || selected >= len(labels) {
		selected = 0
	}
	from := ""
	if len(labels) > 0 {
		from = labels[selected]
	}
	if len(senderAccounts) != len(senders) {
		senderAccounts = make([]mc.Account, len(senders))
		for j := range senderAccounts {
			senderAccounts[j] = ac
		}
	}
	initial := append([]mc.Attachment(nil), files...)
	current := append([]mc.Attachment(nil), files...)
	c := &composer{
		app:            a,
		account:        ac,
		senders:        senders,
		senderAccounts: append([]mc.Account(nil), senderAccounts...),
		labels:         labels,
		mode:           mode,
		inline:         inline,
		originInline:   inline,
		target:         target,
		inReplyTo:      d.InReplyTo,
		initialFiles:   initial,
		from:           ui.NewSignal(from),
		to:             ui.NewSignal(d.To),
		cc:             ui.NewSignal(d.Cc),
		bcc:            ui.NewSignal(d.Bcc),
		subject:        ui.NewSignal(d.Subject),
		body:           ui.NewSignal(d.Body),
		ccOpen:         ui.NewSignal(strings.TrimSpace(d.Cc) != "" || strings.TrimSpace(d.Bcc) != ""),
		attachments:    ui.NewSignal(&current),
		sending:        ui.NewSignal(false),
		failure:        ui.NewSignal(""),
		confirming:     ui.NewSignal(false),
		saveError:      ui.NewSignal(""),
		recoveryInfo:   ui.NewSignal(""),
	}
	c.initial = c.values()
	a.composers = append(a.composers, c)
	return c
}

func (c *composer) values() composerValues {
	return composerValues{c.from.Peek(), c.to.Peek(), c.cc.Peek(), c.bcc.Peek(), c.subject.Peek(), c.body.Peek()}
}

// dirty reports whether the draft has unsent changes from when it opened.
func (c *composer) dirty() bool {
	if c.recovered && !c.allowClose && !c.finished {
		return true
	}
	if c.values() != c.initial {
		return true
	}
	files := *c.attachments.Peek()
	if len(files) != len(c.initialFiles) {
		return true
	}
	for j := range files {
		if files[j].Name != c.initialFiles[j].Name || !bytes.Equal(files[j].Data, c.initialFiles[j].Data) {
			return true
		}
	}
	return false
}

func (c *composer) senderIndex(label string) int {
	for j, l := range c.labels {
		if l == label {
			return j
		}
	}
	return -1
}

func (c *composer) sender() (mc.Identity, bool) {
	j := c.senderIndex(c.from.Peek())
	if j < 0 || j >= len(c.senders) {
		return mc.Identity{}, false
	}
	return c.senders[j], true
}

func (c *composer) senderSelection() (mc.Account, mc.Identity, bool) {
	j := c.senderIndex(c.from.Peek())
	if j < 0 || j >= len(c.senders) || j >= len(c.senderAccounts) {
		return mc.Account{}, mc.Identity{}, false
	}
	return c.senderAccounts[j], c.senders[j], true
}

// send posts one submission and ignores repeated input while it runs. A
// failure keeps the draft, its attachments and the error message.
func (c *composer) send(win *ui.Context) {
	if c.sending.Peek() {
		return
	}
	account, identity, ok := c.senderSelection()
	if !ok {
		c.failure.Set("请选择有效的发件身份")
		return
	}
	draft := mc.Draft{
		To: c.to.Peek(), Cc: c.cc.Peek(), Bcc: c.bcc.Peek(),
		Subject: c.subject.Peek(), Body: c.body.Peek(), InReplyTo: c.inReplyTo,
		Attachments: append([]mc.Attachment(nil), *c.attachments.Peek()...),
	}
	deliver := c.app.deliverMail
	c.flushDraft()
	c.sending.Set(true)
	c.failure.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		id, raw, archiveErr, err := deliver(ctx, account, identity, draft)
		win.Post(func() {
			c.finish(account, identity, id, raw, archiveErr, err)
		})
	}()
}

func (c *composer) finish(account mc.Account, identity mc.Identity, id string, raw []byte, archiveErr, err error) {
	c.sending.Set(false)
	if err != nil {
		c.failure.Set("发送失败 · " + err.Error())
		c.flushDraft()
		return
	}
	if archiveErr != nil {
		job := &copyJob{id: id, account: account, identity: identity, next: c.app.pending.Peek()}
		if id == "" {
			job.raw = raw
		}
		c.app.pending.Set(job)
		note := "SMTP 已接受邮件，归档失败，请勿重发"
		if id == "" {
			note += "，重试副本仅本次有效"
		}
		c.app.status.Set(note + " · " + archiveErr.Error())
	} else {
		c.app.status.Set("SMTP 已接受邮件")
	}
	c.allowClose = true
	c.discardLocalDraft()
	if c.inline {
		if c.app.inline.Peek() == c {
			c.app.inline.Set(nil)
		}
		return
	}
	c.close()
}

func (c *composer) addFiles(win *ui.Context) {
	if c.sending.Peek() {
		return
	}
	prev := append([]mc.Attachment(nil), *c.attachments.Peek()...)
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: true})
		if err != nil {
			win.Post(func() { c.failure.Set("添加附件失败 · " + err.Error()) })
			return
		}
		next := prev
		size := 0
		for _, f := range next {
			size += len(f.Data)
		}
		for _, p := range paths {
			f, e := readFile(p)
			if e != nil {
				win.Post(func() { c.failure.Set("添加附件失败 · " + e.Error()) })
				return
			}
			size += len(f.Data)
			if size > mailcache.MaxDraftAttachmentBytes {
				win.Post(func() { c.failure.Set("添加附件失败 · 附件总计超过 18 MiB") })
				return
			}
			next = append(next, f)
		}
		if len(next) == len(prev) {
			return
		}
		win.Post(func() {
			c.failure.Set("")
			c.attachments.Set(&next)
		})
	}()
}

// requestClose is the window's close button. With a real window the
// OnClose listener decides whether to prompt; the tester path runs the
// same rule directly.
func (c *composer) requestClose() {
	if c.window != nil {
		c.window.Close()
		return
	}
	if c.allowClose || !c.dirty() {
		c.closed = true
		return
	}
	c.confirming.Set(true)
}

// closeRequested is the window's OnClose listener. Unsent changes need an
// explicit discard before the window may close.
func (c *composer) closeRequested(e *mygo.CloseEvent) {
	if c.allowClose || !c.dirty() {
		return
	}
	e.PreventDefault()
	c.confirming.Set(true)
}

func (c *composer) close() {
	if c.window != nil {
		c.window.Close()
		return
	}
	c.closed = true
}

func (a *app) deliverMessage(ctx context.Context, ac mc.Account, i mc.Identity, d mc.Draft) (id string, raw []byte, archiveErr, err error) {
	result, err := a.client.Deliver(ctx, ac, i, d)
	if err != nil {
		return "", nil, nil, err
	}
	if !result.Accepted {
		return "", nil, nil, errors.New("SMTP 未接受邮件")
	}
	if len(result.Raw) == 0 {
		return "", nil, nil, nil
	}
	raw = result.Raw
	if a.disk != nil {
		id, _ = a.disk.QueueSent(context.WithoutCancel(ctx), ac, i, raw)
	}
	archiveErr = a.client.ArchiveSent(ctx, ac, i, raw)
	if archiveErr == nil && id != "" {
		archiveErr = a.disk.FinishSent(context.WithoutCancel(ctx), id)
	}
	return id, raw, archiveErr, nil
}

func (a *app) showComposeWindow(c *composer) {
	title := c.windowTitle()
	w := mygo.NewWindow(mygo.WindowOptions{
		Title: title, Frameless: true, StateKey: "compose",
		Width: 880, Height: 720, MinWidth: 640, MinHeight: 520,
		Content: ui.View(c.windowView),
	})
	c.window = w
	w.OnClose(c.closeRequested)
	hideWindowBorder(w.NativeHandle())
	w.Focus()
}

// newMessage opens a new-mail window for the mailbox currently open in the
// main window. The draft keeps that account even if the inbox later moves.
func (a *app) newMessage() {
	if a.locked.Peek() {
		return
	}
	cfg := *a.config.Peek()
	ac := a.box.Peek().Account
	if ac.ID == "" || len(cfg.Accounts) == 0 {
		a.enterMode("添加邮箱", "")
		return
	}
	for _, item := range cfg.Accounts {
		if item.ID == ac.ID {
			ac = item
		}
	}
	senders := cfg.Senders(ac)
	c := a.buildComposer(ac, senders, 0, "写邮件", mc.Draft{}, nil, false, key{})
	a.openComposer(c)
}

// forwardMessage opens a new window holding the selected message as a
// quoted forward, carrying its attachments along.
func (a *app) forwardMessage() {
	if a.locked.Peek() {
		return
	}
	b := *a.box.Peek()
	k := a.chosen.Peek()
	m := a.message.Peek()
	if m == nil || b.key(m.Summary) != k {
		return
	}
	cfg := *a.config.Peek()
	ac := b.Account
	for _, item := range cfg.Accounts {
		if item.ID == ac.ID {
			ac = item
		}
	}
	senders, selected := senderChoices(cfg, ac, nil)
	d := reply(m.Summary, m.Body, "转发", cfg)
	c := a.buildComposer(ac, senders, selected, "转发", d, m.Attachments, false, key{})
	a.openComposer(c)
}

// mainClosing asks before dropping a dirty inline reply when the main
// window closes. The window closes again once the user confirms.
func (a *app) mainClosing(w *mygo.Window, e *mygo.CloseEvent) {
	inline := a.inline.Peek()
	if a.allowMainClose || inline == nil {
		return
	}
	if !inline.dirty() {
		inline.discardLocalDraft()
		return
	}
	e.PreventDefault()
	a.askDiscardInline(func() {
		a.allowMainClose = true
		if w != nil {
			w.Close()
		}
	})
}

// replyInline opens the reply or reply-all editor inside the reader. The
// original message stays visible below it.
func (a *app) replyInline(mode string) {
	if a.locked.Peek() {
		return
	}
	b := *a.box.Peek()
	k := a.chosen.Peek()
	j := b.find(k)
	m := a.message.Peek()
	if j < 0 || m == nil || b.key(m.Summary) != k {
		return
	}
	if cur := a.inline.Peek(); cur != nil && cur.target == k && cur.mode == mode {
		return
	}
	cfg := *a.config.Peek()
	ac := b.Account
	summary := b.Items[j]
	body := m.Body
	start := func() {
		senders, selected := senderChoices(cfg, ac, &summary)
		d := reply(summary, body, mode, cfg)
		c := a.buildComposer(ac, senders, selected, mode, d, nil, true, k)
		a.inline.Set(c)
		if a.readerScroll != nil {
			a.readerScroll.ScrollTo(0, 0)
		}
	}
	if a.inline.Peek() != nil {
		a.askDiscardInline(start)
		return
	}
	start()
}

// discardInline closes the inline editor, asking first when it has unsent
// changes.
func (a *app) discardInline() {
	a.askDiscardInline(func() {})
}

// askDiscardInline runs next after the inline reply is closed. A dirty
// draft shows the discard confirmation instead, running next once the
// user confirms.
func (a *app) askDiscardInline(next func()) {
	inline := a.inline.Peek()
	if inline != nil && inline.dirty() {
		a.discardAction = next
		a.discard.Set(true)
		return
	}
	if inline != nil {
		inline.discardLocalDraft()
	}
	a.inline.Set(nil)
	next()
}

func (c *composer) windowView() {
	c.ctx = ui.Current()
	ui.OnCleanup(func() {
		c.closed = true
		c.cancelSaveTimer()
	})
	c.watchDraft()
	ui.Watch(c.app.textSize.Get, func(_, _ string) { c.app.applyTextTheme(ui.Current()) })
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(func() {
		c.windowBar()
		ui.Column().Style(wide, grow, s.Padding(20, 24), s.Gap(10), s.MinHeight(0)).Children(func() {
			c.inputs(false)
			c.draftNotices()
			c.errorBanner()
			c.actions()
		})
		ui.AlertDialog(c.confirming, "放弃未发送的邮件？", "邮件内容尚未发送。放弃后将删除本地草稿，无法恢复。",
			ui.AlertButton{Label: "继续编辑"},
			ui.AlertButton{Label: "放弃并关闭", Destructive: true, OnClick: func() {
				c.confirming.Set(false)
				c.allowClose = true
				c.discardLocalDraft()
				c.close()
			}},
		)
	})
}

func (c *composer) windowBar() {
	ui.Row().Style(wide, s.Height(36), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().DragWindow().Style(grow, s.Height(s.Fill), s.PaddingLeft(14), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(mailIcon).Style(s.FontSize(18), s.TextColor(s.Palette.Accent))
			ui.Text(c.windowTitle()).Style(c.app.font(15), s.FontWeight(s.Bold))
		})
		ui.Button("").Label("最小化").Tooltip("最小化").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			if c.window != nil {
				c.window.Minimize()
			}
		}).Children(func() { ui.Icon(minimizeIcon).Style(s.FontSize(16)) })
		ui.Button("").Label("关闭").Tooltip("关闭窗口").Style(flat, s.Width(46), s.Height(s.Fill), s.Radius(0)).OnClick(func() {
			c.requestClose()
		}).Children(func() { ui.Icon(closeIcon).Style(s.FontSize(16)) })
	})
}

func (c *composer) inlineView() {
	c.ctx = ui.Current()
	c.watchDraft()
	ui.Column().Style(wide, s.Gap(10), s.Padding(16), s.Radius(12), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
			ui.Text(c.mode).Style(c.app.font(16), s.FontWeight(s.Bold), grow)
			ui.Button("放弃").Style(flat).Disabled(c.sending).OnClick(func() { c.app.discardInline() })
		})
		c.inputs(true)
		c.draftNotices()
		c.errorBanner()
		c.actions()
	})
}

func (c *composer) inputs(inline bool) {
	col := ui.Column().Disabled(c.sending).Style(wide, s.Gap(10))
	if !inline {
		col.Style(grow, s.MinHeight(0))
	}
	col.Children(func() {
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("发件人").Style(c.app.muted(), s.Width(60))
			ui.Select(c.from, c.labels).Label("发件人").Style(grow)
		})
		ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("收件人").Style(c.app.muted(), s.Width(60))
			ui.TextInput(c.to).Placeholder("多个地址用逗号分隔").Label("收件人").Style(grow)
			ui.Button(func() string {
				if c.ccOpen.Get() {
					return "收起抄送/密送"
				}
				return "抄送/密送"
			}).Style(flat).OnClick(func() { c.ccOpen.Set(!c.ccOpen.Peek()) })
		})
		ui.Show(c.ccOpen.Get, func() {
			c.textRow("抄送", c.cc)
			c.textRow("密送", c.bcc)
		})
		c.textRow("主题", c.subject)
		body := ui.TextArea(c.body).Placeholder("正文")
		body.Label("正文")
		if inline {
			body.Lines(6, 16).Style(wide)
		} else {
			body.Style(wide, grow, s.MinHeight(160))
		}
		body.OnSubmit(func() { c.send(ui.Current()) })
	})
}

func (c *composer) textRow(label string, sig *ui.Signal[string]) {
	ui.Row().Style(wide, s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(c.app.muted(), s.Width(60))
		ui.TextInput(sig).Label(label).Style(grow)
	})
}

func (c *composer) errorBanner() {
	ui.Show(func() bool { return c.failure.Get() != "" }, func() {
		ui.Text(c.failure).Style(wide, s.TextColor(s.Palette.Danger), c.app.font(13)).Selectable()
	})
}

func (c *composer) actions() {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Button("添加附件").Disabled(c.sending).OnClick(func() { c.addFiles(ui.Current()) })
		ui.Text(func() string {
			var names []string
			for _, f := range *c.attachments.Get() {
				names = append(names, f.Name)
			}
			return strings.Join(names, "，")
		}).Style(c.app.muted(), grow, s.MaxLines(2))
		ui.Show(func() bool { return len(*c.attachments.Get()) > 0 }, func() {
			ui.Button("清空附件").Disabled(c.sending).OnClick(func() {
				empty := []mc.Attachment{}
				c.attachments.Set(&empty)
			})
		})
		ui.PrimaryButton("发送").Disabled(c.sending).Tooltip("Ctrl + Enter 在正文中发送").OnClick(func() {
			c.send(ui.Current())
		})
	})
}
