package app

import (
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// openSettings shows the settings page with the given account selected.
// An unknown or empty ID falls back to the account that is open in the
// inbox, then to the first configured account.
func (a *app) openSettings(id string) {
	if a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	if _, ok := accountByID(cfg.Accounts, id); !ok {
		id = ""
		if current, ok := accountByID(cfg.Accounts, a.Box.Peek().Account.ID); ok {
			id = current.ID
		}
		if id == "" && len(cfg.Accounts) > 0 {
			id = cfg.Accounts[0].ID
		}
	}
	a.SettingsID.Set(id)
	a.PrefsOpen.Set(false)
	a.StorageOpen.Set(false)
	a.SyncOpen.Set(false)
	a.enterMode("设置", "")
}

// settingsAccount resolves the account whose details the settings page and
// its forms act on. It is the only source for that target so a form can
// never attach an identity to a different mailbox.
func (a *app) settingsAccount() (mc.Account, bool) {
	cfg := a.Config.Peek()
	if ac, ok := accountByID(cfg.Accounts, a.SettingsID.Peek()); ok {
		return ac, true
	}
	if ac, ok := accountByID(cfg.Accounts, a.Box.Peek().Account.ID); ok {
		return ac, true
	}
	if len(cfg.Accounts) > 0 {
		return cfg.Accounts[0], true
	}
	return mc.Account{}, false
}

// refreshAccount syncs the inbox of ac, switching to it when it is not the
// account already open.
func (a *app) refreshAccount(ac mc.Account) {
	if a.Locked.Peek() {
		return
	}
	if a.Box.Peek().Account.ID == ac.ID {
		a.sync(false)
		return
	}
	a.openForced(ac, "INBOX")
}
