package app

import mc "github.com/weilence/mailvell/internal/mailcore"

// accountByID returns the configured account with the given ID.
func accountByID(accounts []mc.Account, id string) (mc.Account, bool) {
	for _, ac := range accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return mc.Account{}, false
}

// currentAccount resolves an account from the latest saved configuration.
func (a *app) currentAccount(id string) (mc.Account, bool) {
	cfg := a.Config.Peek()
	if cfg == nil {
		return mc.Account{}, false
	}
	return accountByID(cfg.Accounts, id)
}

// senderByID resolves one of an account's senders: its default identity or an
// extra identity that belongs to the account.
func senderByID(cfg mc.Config, ac mc.Account, id string) (mc.Identity, bool) {
	for _, i := range cfg.Senders(ac) {
		if i.ID == id {
			return i, true
		}
	}
	return mc.Identity{}, false
}

// identityByID resolves an extra sender identity belonging to the account.
func identityByID(identities []mc.Identity, accountID, id string) (mc.Identity, bool) {
	for _, i := range identities {
		if i.AccountID == accountID && i.ID == id {
			return i, true
		}
	}
	return mc.Identity{}, false
}
