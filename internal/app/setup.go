package app

import (
	"context"

	view "github.com/weilence/mailvell/internal/ui"
)

func (a *app) addPreset(sub view.PresetSubmission, onSaved func()) {
	d := a.form
	if d == nil || d.win == nil || d.win.IsDestroyed() {
		return
	}
	cfg := *a.Config.Peek()
	email, display, code := sub.Email, sub.Name, sub.Secret
	d.state.Error.Set("")
	a.runForm("验证邮箱", d.state.Error, func(ctx context.Context) (func(), error) {
		next, err := a.store.AddPreset(ctx, cfg, email, display, code, a.client.VerifyPreset)
		return func() {
			if onSaved != nil && !d.win.IsDestroyed() {
				onSaved()
			}
			a.updateConfig(next)
			a.closeFormDialog(d)
			a.addedAccount(next, nil)
		}, err
	})
}
