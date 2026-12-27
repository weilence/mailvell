package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DialogState is the feedback owned by one account or identity dialog. Input
// signals stay with the dialog's view, so a failed save keeps every field in
// place while the reason is shown beside the form.
type DialogState struct {
	Error *ui.Signal[string]
}

func NewDialogState() *DialogState {
	return &DialogState{Error: ui.NewSignal("")}
}

func (v *View) windowRoot(content func()) {
	v.windowTheme()
	ui.Column().Style(full, s.Background(s.Palette.Background)).Children(content)
}

// SettingsContent returns the content of the independent settings window.
func (v *View) SettingsContent() func() {
	return func() {
		v.windowRoot(v.settings)
	}
}

// AddAccountDialogContent returns the add-account dialog with both the quick
// preset path and the manual IMAP/SMTP form.
func (v *View) AddAccountDialogContent(d *DialogState) func() {
	return func() {
		v.windowRoot(func() { v.addMailbox(d) })
	}
}

// SetupDialogContent returns the edit-account or sender-identity dialog. The
// application resolves the target once and the UI only renders and submits it.
func (v *View) SetupDialogContent(m SetupModel, d *DialogState) func() {
	return func() {
		v.windowRoot(func() { v.renderSetup(m, d) })
	}
}
