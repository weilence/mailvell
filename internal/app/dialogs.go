package app

import (
	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

type formKind int

const (
	formAddAccount formKind = iota
	formEditAccount
	formAddIdentity
	formEditIdentity
)

type formDialog struct {
	kind  formKind
	owner nativeWindow
	win   nativeWindow
	state *view.DialogState
}

func (a *app) formOpen() bool {
	return a.form != nil && a.form.win != nil && !a.form.win.IsDestroyed()
}

func (a *app) openAddAccount(fromSettings bool) {
	if a.Locked.Peek() {
		return
	}
	if a.formOpen() {
		a.form.win.Focus()
		return
	}
	state := view.NewDialogState()
	a.openFormWindow(formAddAccount, a.formOwner(fromSettings), "添加邮箱", 900, 720, state,
		a.views.AddAccountDialogContent(state))
}

func (a *app) editAccount(accountID string) {
	if a.Locked.Peek() {
		return
	}
	if a.formOpen() {
		a.form.win.Focus()
		return
	}
	cfg := *a.Config.Peek()
	ac, ok := accountByID(cfg.Accounts, accountID)
	model := view.SetupModel{Label: "编辑邮箱", Edit: true}
	if ok {
		model.Account = ac
		model.Target = ac
	} else {
		model.Problem = "未找到要编辑的邮箱账户"
	}
	a.openSetupDialog(formEditAccount, model, 940, 760)
}

func (a *app) addIdentity(accountID string) {
	if a.Locked.Peek() {
		return
	}
	if a.formOpen() {
		a.form.win.Focus()
		return
	}
	cfg := *a.Config.Peek()
	ac, ok := accountByID(cfg.Accounts, accountID)
	model := view.SetupModel{
		Label: "添加发件身份", Extra: true,
		Target: mc.Account{
			Incoming: mc.Endpoint{Port: "993", Security: "TLS"},
			Outgoing: mc.Endpoint{Port: "465", Security: "TLS"},
		},
	}
	if ok {
		model.Account = ac
	} else {
		model.Problem = "尚未添加邮箱账户"
	}
	a.openSetupDialog(formAddIdentity, model, 900, 720)
}

func (a *app) editIdentity(accountID, identityID string) {
	if a.Locked.Peek() {
		return
	}
	if a.formOpen() {
		a.form.win.Focus()
		return
	}
	cfg := *a.Config.Peek()
	ac, ok := accountByID(cfg.Accounts, accountID)
	model := view.SetupModel{
		Label: "编辑发件身份", Extra: true, Edit: true,
		Target: mc.Account{
			Incoming: mc.Endpoint{Port: "993", Security: "TLS"},
			Outgoing: mc.Endpoint{Port: "465", Security: "TLS"},
		},
	}
	if !ok {
		model.Problem = "尚未添加邮箱账户"
	} else {
		model.Account = ac
		if identity, found := identityByID(cfg.Identities, ac.ID, identityID); found {
			model.Target.ID, model.Target.Email, model.Target.Name = identity.ID, identity.Email, identity.Name
			model.Target.Outgoing, model.Target.SentFolder, model.Target.ServerSaves = identity.Outgoing, identity.SentFolder, identity.ServerSaves
		} else {
			model.Problem = "未找到要编辑的发件身份"
		}
	}
	a.openSetupDialog(formEditIdentity, model, 900, 720)
}

func (a *app) openSetupDialog(kind formKind, model view.SetupModel, width, height int) {
	state := view.NewDialogState()
	a.openFormWindow(kind, a.formOwner(true), model.Label, width, height, state,
		a.views.SetupDialogContent(model, state))
}

func (a *app) openFormWindow(kind formKind, owner nativeWindow, title string, width, height int,
	state *view.DialogState, content func()) {
	win := a.newWindow(windowSpec{
		title: title, width: width, height: height,
		minWidth: 820, minHeight: 600,
		parent: owner, modal: true, content: content,
	})
	if win == nil || win.IsDestroyed() {
		return
	}
	d := &formDialog{kind: kind, owner: owner, win: win, state: state}
	a.form = d
	win.OnClose(func(e *mygo.CloseEvent) {
		if a.Locked.Peek() {
			e.PreventDefault()
			state.Error.Set("正在保存，请稍候后关闭")
		}
	})
	win.OnClosed(func() {
		if a.form == d {
			a.form = nil
		}
	})
}

func (a *app) closeForm() {
	if a.formOpen() {
		a.form.win.Close()
	}
}

func (a *app) closeFormDialog(d *formDialog) {
	if d != nil && a.form == d && !d.win.IsDestroyed() {
		d.win.Close()
	}
}
