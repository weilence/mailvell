package app

import (
	"context"

	view "github.com/weilence/mailvell/internal/ui"
)

func (a *app) addPreset(sub view.PresetSubmission, onSaved func()) {
	cfg := *a.Config.Peek()
	email, display, code := sub.Email, sub.Name, sub.Secret
	a.run("验证邮箱", true, func(ctx context.Context) (func(), error) {
		next, err := a.store.AddPreset(ctx, cfg, email, display, code, a.client.VerifyPreset)
		return func() {
			if onSaved != nil {
				onSaved()
			}
			a.updateConfig(next)
			a.back = ""
			a.Mode.Set("")
			a.open(next.Accounts[len(next.Accounts)-1], "INBOX")
		}, err
	})
}
