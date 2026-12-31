package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	acct "github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/drafts"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	composerui "github.com/weilence/mailvell/internal/ui/composer"
)

// reply builds the same initial content for inline and standalone editors.
func reply(s mailmodel.Summary, body, mode string, c mc.Config) mailmodel.Draft {
	d := mailmodel.Draft{Subject: s.Subject, Body: "\n\n" + s.Date.Local().Format("2006-01-02 15:04") + "  " + codec.AddressDisplay(s.From, true) + " 写道：\n> " + strings.ReplaceAll(body, "\n", "\n> ")}
	if mode == "转发" {
		if !strings.HasPrefix(strings.ToLower(d.Subject), "fwd:") {
			d.Subject = "Fwd: " + s.Subject
		}
		d.Body = "\n\n---------- 转发的邮件 ----------\n发件人: " + codec.AddressDisplay(s.From, true) + "\n日期: " + s.Date.Local().Format("2006-01-02 15:04") + "\n主题: " + s.Subject + "\n收件人: " + codec.AddressDisplay(s.To, true)
		if s.Cc != "" {
			d.Body += "\n抄送: " + codec.AddressDisplay(s.Cc, true)
		}
		d.Body += "\n\n" + body
		return d
	}
	d.RemoteThread = s.RemoteThread
	d.InReplyTo = s.MessageID
	d.References = s.Thread.References
	if d.References == "" && s.Parent != "" {
		d.References = s.Parent
	}
	d.To = s.ReplyTo
	if d.To == "" {
		d.To = s.From
	}
	if mode == "回复至邮件列表" {
		d.To = s.Headers.ListPostAddress()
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

func readFile(path string) (mailmodel.Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return mailmodel.Attachment{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, storage.MaxDraftAttachmentBytes+1))
	if len(data) > storage.MaxDraftAttachmentBytes {
		return mailmodel.Attachment{}, fmt.Errorf("附件超过 18 MiB")
	}
	return mailmodel.Attachment{Name: filepath.Base(path), Data: data}, err
}

func senderChoices(cfg mc.Config, ac acct.Account, replyTo *mailmodel.Summary) ([]acct.Identity, int) {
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
func senderLabels(senders []acct.Identity) []string {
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

// composer joins the native UI view with application-owned account, sender
// and draft lifecycle state.
type composer struct {
	*composerui.Form
	Context        *myui.Context
	Target         key
	Editor         *drafts.Editor
	app            *app
	account        acct.Account
	senders        []acct.Identity
	senderAccounts []acct.Account
	remoteThread   string
	inReplyTo      string
	references     string
	initial        composerValues
	initialFiles   []mailmodel.Attachment
	source         storage.DraftSource
	parked         bool
	origin         drafts.Origin
	win            nativeWindow
	closed         bool
	sendSerial     int
}

func (a *app) buildComposer(ac acct.Account, senders []acct.Identity, selected int, mode string, d mailmodel.Draft, files []mailmodel.Attachment, inline bool, target key) *composer {
	accounts := make([]acct.Account, len(senders))
	for j := range accounts {
		accounts[j] = ac
	}
	return a.newComposer(ac, senders, accounts, selected, mode, d, files, inline, target)
}

func (a *app) newComposer(ac acct.Account, senders []acct.Identity, senderAccounts []acct.Account, selected int, mode string, d mailmodel.Draft, files []mailmodel.Attachment, inline bool, target key) *composer {
	labels := senderLabels(senders)
	if selected < 0 || selected >= len(labels) {
		selected = 0
	}
	from := ""
	if len(labels) > 0 {
		from = labels[selected]
	}
	if len(senderAccounts) != len(senders) {
		senderAccounts = make([]acct.Account, len(senders))
		for j := range senderAccounts {
			senderAccounts[j] = ac
		}
	}
	initial := append([]mailmodel.Attachment(nil), files...)
	uiComposer := composerui.New(mode, labels, d, files, inline)
	uiComposer.From.Set(from)
	c := &composer{
		Form:           uiComposer,
		Target:         target,
		app:            a,
		account:        ac,
		senders:        senders,
		senderAccounts: append([]acct.Account(nil), senderAccounts...),
		remoteThread:   d.RemoteThread,
		inReplyTo:      d.InReplyTo,
		references:     d.References,
		initialFiles:   initial,
	}
	c.initial = c.values()
	c.Editor = drafts.NewEditor(drafts.EditorOptions{
		Service: a.draftService,
		Schedule: func(delay time.Duration, fn func()) func() {
			ctx := c.Context
			if ctx == nil {
				return nil
			}
			return ctx.After(delay, fn)
		},
		Snapshot:  func() (storage.Draft, bool) { return c.draftRecord(), c.changed() },
		Sending:   func() bool { return c.Sending.Peek() },
		Available: func() bool { return a.disk != nil },
		Post: func(fn func()) {
			if ctx := c.Context; ctx != nil {
				ctx.Post(fn)
			} else {
				fn()
			}
		},
		Notify: func(ev drafts.Event) { a.handleDraftEvent(c, ev) },
		Report: func(err error) { a.reportDraftProblem("草稿删除失败 · " + err.Error()) },
	})
	a.composers = append(a.composers, c)
	return c
}

func (c *composer) values() composerValues {
	return composerValues{c.From.Peek(), c.To.Peek(), c.Cc.Peek(), c.Bcc.Peek(), c.Subject.Peek(), c.MessageText()}
}

func (c *composer) changed() bool {
	if c.values() != c.initial {
		return true
	}
	files := *c.Attachments.Peek()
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

// dirty reports whether the draft has unsent changes from when it opened.
func (c *composer) dirty() bool {
	if c.Editor.Recovered() && !c.Editor.AllowClose() && !c.Editor.Finished() {
		return true
	}
	return c.changed()
}

func (c *composer) senderIndex(label string) int {
	return c.SenderIndex(label)
}

func (c *composer) senderSelection() (acct.Account, acct.Identity, bool) {
	j := c.senderIndex(c.From.Peek())
	if j < 0 || j >= len(c.senders) || j >= len(c.senderAccounts) {
		return acct.Account{}, acct.Identity{}, false
	}
	return c.senderAccounts[j], c.senders[j], true
}

func (c *composer) identityIssueValue(from string) string {
	return c.Form.IdentityIssueValue(from)
}

// send posts one submission and ignores repeated input while it runs. A
// failure keeps the draft, its attachments and the error message.
func (c *composer) send(win *myui.Context) {
	if c.closed || c.Sending.Peek() {
		return
	}
	account, identity, ok := c.senderSelection()
	if account.ID != "" && c.app.switchingAccount == account.ID {
		c.Failure.Set("正在更新邮箱账号，请稍后再发送")
		return
	}
	if _, found := c.app.Config.Peek().AccountByID(account.ID); ok && !found {
		c.Failure.Set("邮箱已删除，请重新选择发件身份")
		return
	}
	// A compose window may outlive a browser sign-in. Keep the selected
	// identity, but use the new grant if the same mailbox was reauthorized.
	if current, found := c.app.Config.Peek().AccountByID(account.ID); ok && found && current.Grant.ID != "" && current.Grant != account.Grant && current.Email == account.Email && (current.Incoming == account.Incoming || current.Protocol() != account.Protocol()) {
		account = current
		if identity.ID == account.ID {
			identity = current.DefaultSender()
		}
	}
	if !ok {
		c.Failure.Set("请选择有效的发件身份")
		return
	}
	draft := mailmodel.Draft{
		To: c.To.Peek(), Cc: c.Cc.Peek(), Bcc: c.Bcc.Peek(),
		Subject: c.Subject.Peek(), Body: c.MessageText(), RemoteThread: c.remoteThread, InReplyTo: c.inReplyTo, References: c.references,
		Attachments: append([]mailmodel.Attachment(nil), *c.Attachments.Peek()...),
	}
	deliver := c.app.deliverMail
	fallback := c.app.Win
	c.Editor.Flush()
	c.Sending.Set(true)
	c.Failure.Set("")
	c.sendSerial++
	serial := c.sendSerial
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		id, raw, archiveErr, err := deliver(ctx, account, identity, draft)
		var once sync.Once
		complete := func() {
			once.Do(func() {
				c.finish(serial, account, identity, id, raw, archiveErr, err)
			})
		}
		win.Post(complete)
		// Keep the outcome alive on the main window if this compose window
		// was torn down while the delivery was already in flight. finish is
		// guarded by the once above and by the closed flag on the composer.
		if fallback != nil && fallback != win {
			fallback.Post(complete)
		}
	}()
}

func (c *composer) finish(serial int, account acct.Account, identity acct.Identity, id string, raw []byte, archiveErr, err error) {
	if serial != c.sendSerial {
		return
	}
	if !c.closed {
		c.Sending.Set(false)
	}
	if err != nil {
		if !c.closed {
			c.Failure.Set("发送失败 · " + err.Error())
		}
		// A failed send, including one that raced a forced window teardown,
		// must leave the latest draft available for recovery.
		c.Editor.Flush()
		return
	}
	if archiveErr != nil {
		c.app.delivery.RecordArchiveFailure(id, account, identity, raw)
		c.app.syncArchivePending()
		note := "SMTP 已接受邮件，归档失败，请勿重发"
		if id == "" {
			note += "，重试副本仅本次有效"
		}
		c.app.setStatus(statusPlain, note+" · "+archiveErr.Error())
	} else {
		if account.Protocol() == acct.Graph && identity.ID == account.ID {
			c.app.setStatus(statusPlain, "Microsoft Graph 已接受邮件")
		} else if account.Protocol() == acct.Gmail && identity.ID == account.ID {
			c.app.setStatus(statusPlain, "Gmail 已接受邮件")
		} else {
			c.app.setStatus(statusPlain, "SMTP 已接受邮件")
		}
	}
	c.Editor.MarkAllowClose()
	c.Editor.Discard()
	c.close()
}

func (c *composer) addFiles(win *myui.Context) {
	if c.closed || c.Sending.Peek() {
		return
	}
	post := func(fn func()) {
		win.Post(func() {
			if c.closed || c.Editor.Closed() {
				return
			}
			fn()
		})
	}
	original := c.Attachments.Peek()
	prev := append([]mailmodel.Attachment(nil), *original...)
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: true})
		if err != nil {
			post(func() { c.Failure.Set("添加附件失败 · " + err.Error()) })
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
				post(func() { c.Failure.Set("添加附件失败 · " + e.Error()) })
				return
			}
			size += len(f.Data)
			if size > storage.MaxDraftAttachmentBytes {
				post(func() { c.Failure.Set("添加附件失败 · 附件总计超过 18 MiB") })
				return
			}
			next = append(next, f)
		}
		if len(next) == len(prev) {
			return
		}
		post(func() {
			if c.Sending.Peek() {
				return
			}
			if c.Attachments.Peek() != original {
				c.Failure.Set("附件列表已更改，请重新添加")
				return
			}
			c.Failure.Set("")
			c.Attachments.Set(&next)
		})
	}()
}

// requestClose is the window's close button. With a real window the
// OnClose listener decides whether to prompt; the tester path runs the
// same rule directly.
func (c *composer) requestClose() {
	if c.Sending.Peek() {
		c.Failure.Set("正在发送邮件，请稍候")
		return
	}
	if c.win != nil && !c.win.IsDestroyed() {
		c.win.Close()
		return
	}
	if c.Editor.AllowClose() || !c.dirty() {
		c.windowClosed()
		return
	}
	c.Confirming.Set(true)
}

// closeRequested is the window's OnClose listener. Unsent changes need an
// explicit discard before the window may close.
func (c *composer) closeRequested(e *mygo.CloseEvent) {
	if c.Sending.Peek() {
		e.PreventDefault()
		if !c.closed {
			c.Failure.Set("正在发送邮件，请稍候")
		}
		return
	}
	if c.Editor.AllowClose() || !c.dirty() {
		return
	}
	e.PreventDefault()
	c.Confirming.Set(true)
}

func (c *composer) close() {
	if c.closed {
		return
	}
	if c.win != nil && !c.win.IsDestroyed() {
		c.win.Close()
		return
	}
	c.windowClosed()
}

// windowClosed is idempotent and runs both from the native OnClosed callback
// and from the view cleanup. A forced teardown flushes unsent edits before
// the editor is closed; discard and successful send already prevented a save.
func (c *composer) windowClosed() {
	if c.closed {
		return
	}
	if !c.Editor.Finished() && !c.Editor.AllowClose() {
		c.Editor.Flush()
	}
	c.Editor.MarkClosed()
	c.closed = true
	if d := c.app.InlineDraft.Peek(); d != nil && d.Form == c.Form {
		c.app.InlineDraft.Set(nil)
	}
	c.app.removeComposer(c)
	c.app.publishLocalDrafts()
}

func (a *app) deliverMessage(ctx context.Context, ac acct.Account, i acct.Identity, d mailmodel.Draft) (id string, raw []byte, archiveErr, err error) {
	result, err := a.delivery.Deliver(ctx, ac, i, d)
	if err != nil {
		return "", nil, nil, err
	}
	return result.ID, result.Raw, result.ArchiveErr, nil
}

func (a *app) showComposeWindow(c *composer) {
	title := c.WindowTitle()
	win := a.newWindow(windowSpec{
		title: title, frameless: customTitleBar, stateKey: "compose",
		width: 880, height: 720, minWidth: 640, minHeight: 520,
		content: c.windowView,
	})
	if win == nil || win.IsDestroyed() {
		c.windowClosed()
		return
	}
	c.win = win
	win.OnClose(c.closeRequested)
	win.OnClosed(c.windowClosed)
	win.Focus()
}

// newMessage opens a new-mail window for the mailbox currently open in the
// main window. The draft keeps that account even if the inbox later moves.
func (a *app) newMessage() {
	if a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	ac := a.Box.Peek().Account
	if ac.ID == "" || len(cfg.Accounts) == 0 {
		a.newAccount()
		return
	}
	if latest, ok := cfg.AccountByID(ac.ID); ok {
		ac = latest
	}
	senders := cfg.Senders(ac)
	c := a.buildComposer(ac, senders, 0, "写邮件", mailmodel.Draft{}, nil, false, key{})
	a.openComposer(c)
}

// The usual toolbar actions reuse an active inline editor. Reading another
// message alone never changes the reply target.
func (a *app) respondToMessage(k key, m *mailmodel.Message, mode string) {
	a.respond(k, m, mode, a.InlineDraft.Peek() != nil && mode != "回复至邮件列表")
}

func (a *app) respondInline(k key, m *mailmodel.Message, mode string) {
	if a.Chosen.Peek() != k {
		return
	}
	a.respond(k, m, mode, true)
}

func (a *app) respond(k key, m *mailmodel.Message, mode string, inline bool) {
	if a.Locked.Peek() {
		return
	}
	b := a.Box.Peek()
	summary, ok := a.locate(k)
	if !ok || m == nil || b.Key(m.Summary) != k || (mode == "回复至邮件列表" && summary.Headers.ListPostAddress() == "") {
		return
	}
	if old := a.InlineDraft.Peek(); inline && old != nil {
		if old.Form.Sending.Peek() || old.Form.Confirming.Peek() || old.Target == k && old.Form.Mode == mode {
			return
		}
		old.Leave()
	}
	if a.InlineDraft.Peek() == nil {
		for _, previous := range a.composers {
			if previous.parked && previous.Mode == mode && previous.localDraft().Matches(b, m.Summary) {
				previous.showInline()
				return
			}
		}
	}
	cfg := *a.Config.Peek()
	ac := b.Account
	if latest, ok := cfg.AccountByID(ac.ID); ok {
		ac = latest
	}
	var attachments []mailmodel.Attachment
	matchRecipient := &summary
	if mode == "转发" {
		matchRecipient = nil
		attachments = m.Attachments
	}
	senders, selected := senderChoices(cfg, ac, matchRecipient)
	d := reply(summary, m.Body, mode, cfg)
	if !inline {
		a.openComposer(a.buildComposer(ac, senders, selected, mode, d, attachments, false, key{}))
		return
	}
	c := a.buildComposer(ac, senders, selected, mode, d, attachments, true, k)
	c.source = storage.DraftSource{Scope: storage.Scope(ac), Folder: k.Folder, Validity: k.Validity, UID: k.UID, MessageID: summary.MessageID, RemoteID: summary.RemoteID}
	if !summary.Date.IsZero() {
		c.source.Sent = summary.Date.Local().Format("2006-01-02 15:04:05")
	}
	c.showInline()
}

func (c *composer) confirmDiscard() {
	if c.Sending.Peek() {
		c.Confirming.Set(false)
		c.Failure.Set("正在发送邮件，请稍候")
		return
	}
	c.Confirming.Set(false)
	c.Editor.MarkAllowClose()
	c.Editor.Discard()
	c.close()
}

func (a *app) handleDraftEvent(c *composer, ev drafts.Event) {
	if c.closed {
		return
	}
	switch ev.Kind {
	case drafts.EventSaved, drafts.EventDeleted:
		c.SaveError.Set("")
		a.publishLocalDrafts()
	case drafts.EventSaveFailed:
		if !c.Editor.Closed() {
			c.SaveError.Set("草稿保存失败 · " + ev.Err.Error())
			if c.parked {
				c.popOut()
			}
		}
	case drafts.EventDeleteFailed:
		msg := "草稿删除失败 · " + ev.Err.Error()
		if ev.SetSaveError && !c.Editor.Finished() && !c.Editor.Closed() {
			c.SaveError.Set(msg)
		}
	}
}

func (a *app) reportDraftProblem(msg string) {
	if a.Win == nil {
		return
	}
	a.Win.Post(func() { a.setStatus(statusPlain, msg) })
}

func (a *app) draftRecordFor(c *composer) storage.Draft {
	d := storage.Draft{
		ID:           c.Editor.ID(),
		Mode:         c.Mode,
		RemoteThread: c.remoteThread,
		InReplyTo:    c.inReplyTo,
		References:   c.references,
		To:           c.To.Peek(),
		Cc:           c.Cc.Peek(),
		Bcc:          c.Bcc.Peek(),
		Subject:      c.Subject.Peek(),
		Body:         c.MessageText(),
		Inline:       c.Inline,
		Source:       c.source, QuoteBytes: len(c.Quote.Peek()),
		Attachments: append([]mailmodel.Attachment(nil), *c.Attachments.Peek()...),
	}
	if ac, identity, ok := c.senderSelection(); ok {
		d.AccountID = ac.ID
		d.SenderID = identity.ID
		d.AccountSignature = drafts.AccountSignature(ac)
		d.SenderSignature = drafts.SenderSignature(identity)
	} else {
		d.AccountID = c.origin.AccountID
		d.SenderID = c.origin.SenderID
		d.AccountSignature = c.origin.AccountSignature
		d.SenderSignature = c.origin.SenderSig
	}
	return d
}

func (c *composer) draftRecord() storage.Draft {
	return c.app.draftRecordFor(c)
}

// Discard delegates to the local-draft lifecycle owned by the editor.
func (c *composer) Discard() { c.Editor.Discard() }

// Transfer ownership of the very same form and editor. This keeps its ID,
// sender, attachments and any pending save when leaving the conversation.
func (c *composer) popOut() {
	if c.closed || !c.Inline {
		return
	}
	if c.parked {
		c.parked = false
		c.app.publishLocalDrafts()
	} else {
		c.app.InlineDraft.Set(nil)
	}
	c.Inline = false
	c.Editor.Flush()
	c.app.openComposer(c)
}

func (c *composer) formActions() composerui.Actions {
	return composerui.Actions{Send: c.send, AddFiles: c.addFiles, Edited: c.Editor.Edited, Discard: c.confirmDiscard}
}

func (c *composer) windowView() {
	c.Context = myui.Current()
	myui.OnCleanup(c.windowClosed)
	c.app.views.ComposerWindow(c.Form, c.formActions(), func() {
		if c.win != nil {
			c.win.Minimize()
		}
	}, c.requestClose)
}

func (a *app) retryArchive() {
	if a.Locked.Peek() || a.delivery == nil {
		return
	}
	cfg := *a.Config.Peek()
	a.run("归档", true, func(ctx context.Context) (func(), error) {
		if err := a.delivery.RetryArchive(ctx, cfg); err != nil {
			return nil, err
		}
		return func() { a.syncArchivePending() }, nil
	})
}

func (a *app) syncArchivePending() {
	if a.State == nil {
		return
	}
	a.Pending.Set(a.delivery != nil && a.delivery.HasPending())
}
