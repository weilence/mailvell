package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

const (
	draftSaveDelay    = time.Duration(mc.DefaultDraftDebounceMilliseconds) * time.Millisecond
	chooseSenderLabel = "请选择发件身份"
)

type draftOrigin struct {
	accountID, senderID         string
	accountSignature, senderSig string
}

func draftAccountSignature(a mc.Account) string {
	b, _ := json.Marshal(struct {
		ID, Name, Email, SentFolder string
		ServerSaves                 bool
		Incoming, Outgoing          mc.Endpoint
	}{a.ID, a.Name, a.Email, a.SentFolder, a.ServerSaves, a.Incoming, a.Outgoing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func draftSenderSignature(i mc.Identity) string {
	b, _ := json.Marshal(struct {
		ID, AccountID, Name, Email, SentFolder string
		ServerSaves                            bool
		Outgoing                               mc.Endpoint
	}{i.ID, i.AccountID, i.Name, i.Email, i.SentFolder, i.ServerSaves, i.Outgoing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type draftJob struct {
	isDelete   bool
	draft      mailcache.Draft
	deleteID   string
	savedDone  func(mailcache.Draft, error)
	deleteDone func(error)
}

func (a *app) runDraftWorker() {
	defer close(a.draftDone)
	for {
		<-a.draftWake
		for {
			a.draftMu.Lock()
			if len(a.draftQueue) == 0 {
				closed := a.draftClosed
				a.draftMu.Unlock()
				if closed {
					return
				}
				break
			}
			job := a.draftQueue[0]
			a.draftQueue = a.draftQueue[1:]
			a.draftMu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if job.isDelete {
				err := a.deleteDraft(ctx, job.deleteID)
				cancel()
				if job.deleteDone != nil {
					job.deleteDone(err)
				}
				continue
			}
			saved, err := a.saveDraft(ctx, job.draft)
			cancel()
			if job.savedDone != nil {
				job.savedDone(saved, err)
			}
		}
	}
}

func (a *app) enqueueDraftJob(job draftJob) bool {
	a.draftMu.Lock()
	if a.draftClosed {
		a.draftMu.Unlock()
		return false
	}
	a.draftQueue = append(a.draftQueue, job)
	a.draftMu.Unlock()
	select {
	case a.draftWake <- struct{}{}:
	default:
	}
	return true
}

func (a *app) enqueueDraftSave(d mailcache.Draft, done func(mailcache.Draft, error)) bool {
	return a.enqueueDraftJob(draftJob{draft: d, savedDone: done})
}

func (a *app) enqueueDraftDelete(id string, done func(error)) bool {
	return a.enqueueDraftJob(draftJob{isDelete: true, deleteID: id, deleteDone: done})
}

// stopDrafts persists still-open drafts and waits for queued writes before the
// caller closes the cache. A composer that was sent or discarded is finished
// and is skipped by flushDraft.
func (a *app) stopDrafts() {
	a.draftStopOnce.Do(func() {
		a.flushOpenDrafts()
		a.draftMu.Lock()
		a.draftClosed = true
		a.draftMu.Unlock()
		select {
		case a.draftWake <- struct{}{}:
		default:
		}
		<-a.draftDone
	})
}

func (a *app) flushOpenDrafts() {
	for _, c := range a.composers {
		c.flushDraft()
	}
}

func (a *app) reportDraftProblem(msg string) {
	if a.win == nil {
		return
	}
	a.win.Post(func() { a.status.Set(msg) })
}

func (a *app) draftDebounce() time.Duration {
	if a.config == nil {
		return draftSaveDelay
	}
	cfg := a.config.Peek()
	if cfg == nil {
		return draftSaveDelay
	}
	ms := cfg.EffectiveSync().DraftDebounceMilliseconds
	return time.Duration(ms) * time.Millisecond
}

func (a *app) rescheduleDraftSaves() {
	for _, c := range a.composers {
		if c != nil {
			c.rescheduleDraftSave()
		}
	}
}

func (c *composer) windowTitle() string {
	mode := c.mode
	if mode == "" {
		mode = "写邮件"
	}
	if c.recovered {
		return "恢复草稿 · " + mode
	}
	return mode
}

func (c *composer) identityIssueValue(from string) string {
	if c.senderIndex(from) >= 0 {
		return ""
	}
	if c.identityWarning != "" {
		return c.identityWarning
	}
	return "请选择有效的发件身份。"
}

func (c *composer) identityIssue() string {
	return c.identityIssueValue(c.from.Get())
}

func (c *composer) draftNotices() {
	ui.Show(func() bool { return c.recoveryInfo.Get() != "" }, func() {
		ui.Text(c.recoveryInfo).Style(wide, c.app.muted()).Selectable()
	})
	ui.Show(func() bool { return c.identityIssue() != "" }, func() {
		ui.Text(func() string { return c.identityIssue() }).Style(wide, s.TextColor(s.Palette.Danger), c.app.font(13)).Selectable()
	})
	ui.Show(func() bool { return c.saveError.Get() != "" }, func() {
		ui.Text(c.saveError).Style(wide, s.TextColor(s.Palette.Danger), c.app.font(13)).Selectable()
	})
}

func (c *composer) watchDraft() {
	ui.Watch(c.from.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.to.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.cc.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.bcc.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.subject.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.body.Get, func(_, _ string) { c.draftChanged() })
	ui.Watch(c.attachments.Get, func(_, _ *[]mc.Attachment) { c.draftChanged() })
}

func (c *composer) cancelSaveTimer() {
	if c.saveTimer != nil {
		c.saveTimer()
		c.saveTimer = nil
	}
}

func (c *composer) shouldPersist() bool {
	if c.finished || c.allowClose {
		return false
	}
	if c.recovered {
		return true
	}
	return c.dirty()
}

func (c *composer) draftChanged() {
	if c.finished || c.allowClose || c.closed {
		return
	}
	c.cancelSaveTimer()
	c.saveVersion++
	if c.app.disk == nil || c.ctx == nil {
		return
	}
	c.saveTimer = c.ctx.After(c.app.draftDebounce(), func() {
		c.saveTimer = nil
		c.flushDraft()
	})
}

// rescheduleDraftSave applies a changed debounce delay to an edit that is
// already waiting. Forced flushes (close, send, discard) still bypass it.
func (c *composer) rescheduleDraftSave() {
	if c.saveTimer == nil || c.finished || c.allowClose || c.closed {
		return
	}
	c.cancelSaveTimer()
	if c.app.disk == nil || c.ctx == nil {
		return
	}
	c.saveTimer = c.ctx.After(c.app.draftDebounce(), func() {
		c.saveTimer = nil
		c.flushDraft()
	})
}

// flushDraft queues a snapshot of the current composer without blocking the
// UI thread. The single app draft worker preserves save/delete ordering and
// runs one snapshot at a time, so an in-flight save never overwrites a newer
// edit silently.
func (c *composer) flushDraft() {
	c.cancelSaveTimer()
	if c.finished || c.allowClose {
		return
	}
	if c.app.disk == nil {
		return
	}
	if !c.shouldPersist() {
		c.deleteSavedDraft()
		return
	}
	if c.draftID == "" {
		c.draftID = mc.NewID()
	}
	version := c.saveVersion
	if version > c.queuedVersion {
		c.queuedVersion = version
	}
	rec := c.draftRecord()
	ctx := c.ctx
	ok := c.app.enqueueDraftSave(rec, func(saved mailcache.Draft, err error) {
		if ctx == nil {
			return
		}
		ctx.Post(func() {
			if c.finished {
				return
			}
			if err != nil {
				if !c.closed {
					c.saveError.Set("草稿保存失败 · " + err.Error())
				}
				return
			}
			if c.closed {
				return
			}
			c.saveError.Set("")
			if version > c.savedVersion {
				c.savedVersion = version
			}
			if c.saveVersion > c.queuedVersion && c.saveTimer == nil && !c.sending.Peek() {
				c.draftChanged()
			}
		})
	})
	if !ok && !c.closed {
		c.saveError.Set("草稿保存失败 · 本地草稿存储已关闭")
	}
}

func (c *composer) draftRecord() mailcache.Draft {
	d := mailcache.Draft{
		ID:          c.draftID,
		Mode:        c.mode,
		InReplyTo:   c.inReplyTo,
		To:          c.to.Peek(),
		Cc:          c.cc.Peek(),
		Bcc:         c.bcc.Peek(),
		Subject:     c.subject.Peek(),
		Body:        c.body.Peek(),
		Inline:      c.originInline,
		Attachments: append([]mc.Attachment(nil), *c.attachments.Peek()...),
	}
	if ac, identity, ok := c.senderSelection(); ok {
		d.AccountID = ac.ID
		d.SenderID = identity.ID
		d.AccountSignature = draftAccountSignature(ac)
		d.SenderSignature = draftSenderSignature(identity)
	} else {
		d.AccountID = c.origin.accountID
		d.SenderID = c.origin.senderID
		d.AccountSignature = c.origin.accountSignature
		d.SenderSignature = c.origin.senderSig
	}
	return d
}

func (c *composer) deleteSavedDraft() {
	c.cancelSaveTimer()
	if c.draftID == "" {
		return
	}
	id := c.draftID
	ctx := c.ctx
	c.app.enqueueDraftDelete(id, func(err error) {
		if err == nil {
			return
		}
		msg := "草稿删除失败 · " + err.Error()
		c.app.reportDraftProblem(msg)
		if ctx == nil {
			return
		}
		ctx.Post(func() {
			if !c.finished && !c.closed {
				c.saveError.Set(msg)
			}
		})
	})
}

func (c *composer) discardLocalDraft() {
	c.finished = true
	c.cancelSaveTimer()
	if c.draftID == "" {
		return
	}
	id := c.draftID
	c.app.enqueueDraftDelete(id, func(err error) {
		if err != nil {
			c.app.reportDraftProblem("草稿删除失败 · " + err.Error())
		}
	})
}

func recoveryAccountName(ac mc.Account) string {
	if name := accountName(ac); name != "" {
		return name
	}
	return "邮箱"
}

func normalizeDraftMode(mode string) string {
	switch mode {
	case "写邮件", "回复", "全部回复", "转发":
		return mode
	}
	return "写邮件"
}

func (a *app) buildRecovered(rec mailcache.Draft) *composer {
	cfg := *a.config.Peek()
	mode := normalizeDraftMode(rec.Mode)
	files := append([]mc.Attachment(nil), rec.Attachments...)
	ac, acOK := accountByID(cfg.Accounts, rec.AccountID)
	var senders []mc.Identity
	var accounts []mc.Account
	selected := -1
	warning := ""
	if acOK {
		list := cfg.Senders(ac)
		for _, identity := range list {
			senders = append(senders, identity)
			accounts = append(accounts, ac)
		}
		senderAt := -1
		for j, identity := range list {
			if identity.ID == rec.SenderID {
				senderAt = j
				break
			}
		}
		switch {
		case senderAt < 0:
			warning = "原发件身份已删除，请重新选择发件身份或放弃此草稿。"
		case draftSenderSignature(list[senderAt]) != rec.SenderSignature:
			warning = "原发件身份已修改，请重新选择发件身份或放弃此草稿。"
		case draftAccountSignature(ac) != rec.AccountSignature:
			warning = "原邮箱账户设置已修改，请重新选择发件身份或放弃此草稿。"
		default:
			selected = senderAt
		}
	} else {
		warning = "原邮箱账户已删除，请重新选择发件身份或放弃此草稿。"
		for _, item := range cfg.Accounts {
			for _, identity := range cfg.Senders(item) {
				senders = append(senders, identity)
				accounts = append(accounts, item)
			}
		}
	}
	labels := senderLabels(senders)
	if !acOK {
		for j := range labels {
			labels[j] = recoveryAccountName(accounts[j]) + " · " + labels[j]
		}
	}
	d := mc.Draft{To: rec.To, Cc: rec.Cc, Bcc: rec.Bcc, Subject: rec.Subject, Body: rec.Body, InReplyTo: rec.InReplyTo}
	c := a.newComposer(ac, senders, accounts, selected, mode, d, files, false, key{})
	// newComposer clamps a negative selection; missing identities must stay
	// explicitly unselected so the user cannot silently send as someone else.
	if selected < 0 {
		c.from.Set(chooseSenderLabel)
		c.initial = c.values()
	}
	c.labels = labels
	if selected >= 0 && selected < len(labels) {
		c.from.Set(labels[selected])
		c.initial = c.values()
	}
	c.recovered = true
	c.draftID = rec.ID
	c.originInline = rec.Inline
	c.origin = draftOrigin{accountID: rec.AccountID, senderID: rec.SenderID, accountSignature: rec.AccountSignature, senderSig: rec.SenderSignature}
	c.identityWarning = warning
	if rec.Inline {
		c.recoveryInfo.Set("已从本机恢复未发送的内嵌回复，已作为独立写信窗口打开。")
	} else {
		c.recoveryInfo.Set("已从本机恢复未发送的草稿，继续编辑后会自动保存。")
	}
	return c
}

// restoreDrafts is called after the main window is built. It reads the cache
// off the UI thread and opens every saved draft as a standalone composer.
func (a *app) restoreDrafts(c *ui.Context) {
	if a.draftsLoaded || a.disk == nil {
		return
	}
	a.draftsLoaded = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		drafts, err := a.disk.Drafts(ctx, "")
		c.Post(func() {
			a.draftMu.Lock()
			closed := a.draftClosed
			a.draftMu.Unlock()
			if closed {
				return
			}
			for _, rec := range drafts {
				a.openComposer(a.buildRecovered(rec))
			}
			if err != nil {
				a.status.Set("恢复草稿失败 · " + err.Error())
				return
			}
			if len(drafts) > 0 {
				a.status.Set(fmt.Sprintf("已恢复 %d 份本地草稿", len(drafts)))
			}
		})
	}()
}
