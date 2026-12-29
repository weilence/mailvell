package app

import mc "github.com/weilence/mailvell/internal/mailcore"

// currentAccount resolves an account from the latest saved configuration.
func (a *app) currentAccount(id string) (mc.Account, bool) {
	cfg := a.Config.Peek()
	if cfg == nil {
		return mc.Account{}, false
	}
	return cfg.AccountByID(id)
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
