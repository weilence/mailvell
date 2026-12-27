package app

import (
	"context"
	"errors"
	"strings"

	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

// setupModel resolves the account and target of an add/edit form without
// exposing application state to the UI. The UI renders the returned values.
func (a *app) setupModel(label, initialEmail, initialName string) view.SetupModel {
	extra := strings.HasSuffix(label, "发件身份")
	edit := strings.HasPrefix(label, "编辑")
	cfg := *a.Config.Peek()
	target := mc.Account{
		Name: initialName, Email: initialEmail,
		Incoming: mc.Endpoint{Port: "993", Security: "TLS"},
		Outgoing: mc.Endpoint{Port: "465", Security: "TLS"},
	}
	model := view.SetupModel{Label: label, Extra: extra, Edit: edit, Target: target}
	var ac mc.Account
	if extra || edit {
		var ok bool
		ac, ok = a.settingsAccount()
		if !ok {
			model.Problem = "尚未添加邮箱账户"
			return model
		}
	}
	if extra {
		model.Account = ac
		if edit {
			found := false
			if i, ok := identityByID(cfg.Identities, ac.ID, a.editID); ok {
				target.ID, target.Email, target.Name = i.ID, i.Email, i.Name
				target.Outgoing, target.SentFolder, target.ServerSaves = i.Outgoing, i.SentFolder, i.ServerSaves
				found = true
			}
			if !found {
				model.Problem = "未找到要编辑的发件身份"
				return model
			}
		}
	} else if edit {
		target = ac
	} else if p, ok := mc.LookupPreset(initialEmail); ok {
		target.Incoming, target.Outgoing, target.ServerSaves = p.Incoming, p.Outgoing, p.ServerSaves
		if target.Incoming.Username == p.Outgoing.Username {
			target.Incoming.Username = ""
		}
		target.Outgoing.Username = ""
	}
	model.Target = target
	return model
}

// saveSetup persists the account or sender identity form and then updates the
// runtime configuration, cache state and navigation target. onSaved lets the
// UI clear local password inputs only after a successful write.
func (a *app) saveSetup(sub view.SetupSubmission, onSaved func()) {
	label := sub.Label
	extra := strings.HasSuffix(label, "发件身份")
	edit := strings.HasPrefix(label, "编辑")
	cfg := *a.Config.Peek()
	ac := sub.Account
	item := sub.Target
	item.Name = sub.Name
	item.Email = sub.Email
	item.Outgoing = sub.Outgoing
	item.SentFolder = sub.SentFolder
	item.ServerSaves = sub.ServerSaves
	if !extra {
		item.Incoming = sub.Incoming
	}
	a.run("保存", true, func(ctx context.Context) (func(), error) {
		var next mc.Config
		var err error
		if extra {
			next, err = a.store.PutIdentity(cfg, mc.Identity{
				ID: item.ID, AccountID: ac.ID, Name: item.Name, Email: item.Email,
				Outgoing: item.Outgoing, SentFolder: item.SentFolder, ServerSaves: item.ServerSaves,
			}, sub.SMTPPassword)
		} else {
			next, err = a.store.PutAccount(cfg, item, sub.IMAPPassword, sub.SMTPPassword)
		}
		var warning *mc.CleanupError
		if errors.As(err, &warning) {
			err = nil
		}
		return func() {
			if onSaved != nil {
				onSaved()
			}
			a.updateConfig(next)
			if extra {
				// The identity form always returns to the account it belongs to.
				a.SettingsID.Set(ac.ID)
				a.back = ""
				a.Mode.Set("设置")
				if warning != nil {
					a.setStatus(statusPlain, warning.Error())
				}
				return
			}
			if edit {
				clear(a.cache)
				delete(a.directories, item.ID)
				a.editID = ""
				a.SettingsID.Set(item.ID)
				a.enterMode("设置", "")
				if a.Box.Peek().Account.ID == item.ID {
					a.open(item, "INBOX")
				}
				if warning != nil {
					a.setStatus(statusPlain, warning.Error())
				}
				return
			}
			a.back = ""
			a.Mode.Set("")
			a.open(next.Accounts[len(next.Accounts)-1], "INBOX")
			if warning != nil {
				a.setStatus(statusPlain, warning.Error())
			}
		}, err
	})
}
