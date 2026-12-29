package app

import (
	"context"
	"fmt"
	"time"

	myui "github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/drafts"
	"github.com/weilence/mailvell/internal/storage"
)

func (a *app) flushOpenDrafts() {
	for _, c := range a.composers {
		c.Editor.Flush()
	}
}

// removeComposer forgets a window after its teardown handler ran, so closed
// windows do not retain composer state or receive later global reschedules.
func (a *app) removeComposer(target *composer) {
	for i, c := range a.composers {
		if c == target {
			copy(a.composers[i:], a.composers[i+1:])
			a.composers[len(a.composers)-1] = nil
			a.composers = a.composers[:len(a.composers)-1]
			return
		}
	}
}

func (a *app) rescheduleDraftSaves() {
	for _, c := range a.composers {
		if c != nil {
			c.Editor.Reschedule()
		}
	}
}

func recoveryAccountName(ac account.Account) string {
	name := ac.Name
	if name == "" {
		name = ac.Email
	}
	if name == "" {
		return "邮箱"
	}
	return name
}

func (a *app) buildRecovered(rec storage.Draft) *composer {
	cfg := *a.Config.Peek()
	mode := drafts.NormalizeMode(rec.Mode)
	files := append([]mail.Attachment(nil), rec.Attachments...)
	ac, acOK := cfg.AccountByID(rec.AccountID)
	var senders []account.Identity
	var accounts []account.Account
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
		case drafts.SenderSignature(list[senderAt]) != rec.SenderSignature:
			warning = "原发件身份已修改，请重新选择发件身份或放弃此草稿。"
		case drafts.AccountSignature(ac) != rec.AccountSignature:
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
	d := mail.Draft{To: rec.To, Cc: rec.Cc, Bcc: rec.Bcc, Subject: rec.Subject, Body: rec.Body, RemoteThread: rec.RemoteThread, InReplyTo: rec.InReplyTo, References: rec.References}
	c := a.newComposer(ac, senders, accounts, selected, mode, d, files, false, key{})
	// newComposer clamps a negative selection; missing identities must stay
	// explicitly unselected so the user cannot silently send as someone else.
	if selected < 0 {
		c.From.Set(chooseSenderLabel)
		c.initial = c.values()
	}
	c.Labels = labels
	if selected >= 0 && selected < len(labels) {
		c.From.Set(labels[selected])
		c.initial = c.values()
	}
	c.Recovered = true
	c.Editor.MarkRecovered()
	c.Editor.SetID(rec.ID)
	c.originInline = rec.Inline
	c.origin = drafts.Origin{
		AccountID: rec.AccountID, SenderID: rec.SenderID,
		AccountSignature: rec.AccountSignature, SenderSig: rec.SenderSignature,
	}
	c.IdentityWarning = warning
	if rec.Inline {
		c.RecoveryInfo.Set("已从本机恢复未发送的内嵌回复，已作为独立写信窗口打开。")
	} else {
		c.RecoveryInfo.Set("已从本机恢复未发送的草稿，继续编辑后会自动保存。")
	}
	return c
}

// restoreDrafts is called after the main window is built. It reads the cache
// off the UI thread and opens every saved draft as a standalone composer.
func (a *app) restoreDrafts(c *myui.Context) {
	if a.draftsLoaded || a.disk == nil || a.draftService == nil {
		return
	}
	a.draftsLoaded = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := a.draftService.List(ctx, "")
		c.Post(func() {
			if a.draftService.Closed() {
				return
			}
			for _, rec := range saved {
				a.openComposer(a.buildRecovered(rec))
			}
			if err != nil {
				a.setStatus(statusPlain, "恢复草稿失败 · "+err.Error())
				return
			}
			if len(saved) > 0 {
				a.setStatus(statusPlain, fmt.Sprintf("已恢复 %d 份本地草稿", len(saved)))
			}
		})
	}()
}
