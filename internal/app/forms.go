package app

import (
	"context"
	"errors"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

// setupModel resolves the target of the manual add-account form. Account and
// identity edit dialogs are resolved by the dialog controller from the
// explicit account and identity IDs the user clicked.
func (a *app) setupModel(label, initialEmail, initialName string) view.SetupModel {
	target := mc.Account{
		Name: initialName, Email: initialEmail,
		Incoming: mc.Endpoint{Port: "993", Security: "TLS"},
		Outgoing: mc.Endpoint{Port: "465", Security: "TLS"},
	}
	if p, ok := mc.LookupPreset(initialEmail); ok {
		target.Incoming, target.Outgoing, target.ServerSaves = p.Incoming, p.Outgoing, p.ServerSaves
		if target.Incoming.Username == p.Outgoing.Username {
			target.Incoming.Username = ""
		}
		target.Outgoing.Username = ""
	}
	return view.SetupModel{Label: label, Target: target}
}

// saveSetup persists the active account or sender identity dialog and then
// updates configuration and the affected windows. The dialog stays open on
// failure so every field, including typed secrets, remains available.
func (a *app) saveSetup(sub view.SetupSubmission, onSaved func()) {
	d := a.form
	if d == nil || d.win == nil || d.win.IsDestroyed() {
		return
	}
	kind := d.kind
	cfg := *a.Config.Peek()
	ac := sub.Account
	item := sub.Target
	item.Name = sub.Name
	item.Email = sub.Email
	item.Outgoing = sub.Outgoing
	item.SentFolder = sub.SentFolder
	item.ServerSaves = sub.ServerSaves
	extra := kind == formAddIdentity || kind == formEditIdentity
	if !extra {
		item.Incoming = sub.Incoming
	}
	d.state.Error.Set("")
	a.runForm("保存", d.state.Error, func(ctx context.Context) (func(), error) {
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
			if onSaved != nil && !d.win.IsDestroyed() {
				onSaved()
			}
			a.updateConfig(next)
			a.closeFormDialog(d)
			switch kind {
			case formAddIdentity, formEditIdentity:
				a.SettingsID.Set(ac.ID)
				if warning != nil {
					a.setStatus(statusPlain, warning.Error())
				}
			case formEditAccount:
				a.applyAccountEdit(cfg, item, warning)
			case formAddAccount:
				a.addedAccount(next, warning)
			}
		}, err
	})
}

// applyAccountEdit keeps the open mailbox, search and selection when the
// cache scope did not change. A changed server or login invalidates that
// account's snapshots and reloads its current folder because old messages no
// longer belong to it.
func (a *app) applyAccountEdit(oldCfg mc.Config, item mc.Account, warning *mc.CleanupError) {
	old, had := accountByID(oldCfg.Accounts, item.ID)
	scopeChanged := !had || mailcache.Scope(old) != mailcache.Scope(item)
	a.SettingsID.Set(item.ID)
	if scopeChanged {
		for key := range a.cache {
			if key[0] == item.ID {
				delete(a.cache, key)
			}
		}
		delete(a.directories, item.ID)
		if b := a.Box.Peek(); b.Account.ID == item.ID {
			folder := b.Folder
			if folder == "" {
				folder = "INBOX"
			}
			a.open(item, folder)
		}
	} else {
		b := *a.Box.Peek()
		if b.Account.ID == item.ID {
			b.Account = item
			a.Box.Set(&b)
		}
		for key, cached := range a.cache {
			if key[0] == item.ID && cached != nil {
				copyBox := *cached
				copyBox.Account = item
				a.cache[key] = &copyBox
			}
		}
	}
	if warning != nil {
		a.setStatus(statusPlain, warning.Error())
	}
}

// addedAccount closes the add dialog back to the mail view. The existing
// mailbox, folder, selection and scroll context stay untouched; only a
// first-run window with no account opens the newly added account.
func (a *app) addedAccount(next mc.Config, warning *mc.CleanupError) {
	newAccount := next.Accounts[len(next.Accounts)-1]
	a.SettingsID.Set(newAccount.ID)
	if a.settingsOpen() {
		a.PrefsOpen.Set(false)
		a.StorageOpen.Set(false)
		a.SyncOpen.Set(false)
	}
	if a.Box.Peek().Account.ID == "" {
		a.open(newAccount, "INBOX")
	}
	if warning != nil {
		a.setStatus(statusPlain, warning.Error())
	}
}
