package app

import mc "github.com/weilence/mailvell/internal/mailcore"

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
