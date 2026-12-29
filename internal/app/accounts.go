package app

import (
	"github.com/weilence/mailvell/internal/account"
)

// currentAccount resolves an account from the latest saved configuration.
func (a *app) currentAccount(id string) (account.Account, bool) {
	cfg := a.Config.Peek()
	if cfg == nil {
		return account.Account{}, false
	}
	return cfg.AccountByID(id)
}

// identityByID resolves an extra sender identity belonging to the account.
func identityByID(identities []account.Identity, accountID, id string) (account.Identity, bool) {
	for _, i := range identities {
		if i.AccountID == accountID && i.ID == id {
			return i, true
		}
	}
	return account.Identity{}, false
}
