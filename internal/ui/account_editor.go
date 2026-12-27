package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// NewAccountID selects the unsaved account draft in the account-management
// window. Real account IDs are generated hex strings, so this value cannot
// collide with a stored account.
const NewAccountID = "\x00new"

// ServerDraft holds editable IMAP or SMTP fields for an account or identity.
type ServerDraft struct {
	Host, Port, Security, Username, Password *ui.Signal[string]
}

func newServerDraft(ep mc.Endpoint) ServerDraft {
	return ServerDraft{
		Host: ui.NewSignal(ep.Host), Port: ui.NewSignal(ep.Port), Security: ui.NewSignal(ep.Security),
		Username: ui.NewSignal(ep.Username), Password: ui.NewSignal(""),
	}
}

func (f ServerDraft) setEndpoint(ep mc.Endpoint) {
	f.Host.Set(ep.Host)
	f.Port.Set(ep.Port)
	f.Security.Set(ep.Security)
	f.Username.Set(ep.Username)
}

func (f ServerDraft) reset(ep mc.Endpoint) {
	f.setEndpoint(ep)
	f.Password.Set("")
}

func (f ServerDraft) endpoint(email string) mc.Endpoint {
	username := strings.TrimSpace(f.Username.Peek())
	if username == "" {
		username = email
	}
	return mc.Endpoint{
		Host: strings.TrimSpace(f.Host.Peek()), Port: strings.TrimSpace(f.Port.Peek()),
		Username: username, Security: f.Security.Peek(),
	}
}

// AccountEditor is the inline draft of one mailbox account. Saved accounts
// keep one editor by account ID, so switching the left selection does not
// discard unfinished edits; the new-account draft uses a single editor.
type AccountEditor struct {
	ID           string
	Name         *ui.Signal[string]
	Email        *ui.Signal[string]
	Secret       *ui.Signal[string]
	Incoming     ServerDraft
	Outgoing     ServerDraft
	SentFolder   *ui.Signal[string]
	ServerSaves  *ui.Signal[bool]
	Manual       *ui.Signal[bool]
	ServersOpen  *ui.Signal[bool]
	DeliveryOpen *ui.Signal[bool]
	Error        *ui.Signal[string]
}

func newAccountEditor(ac mc.Account) *AccountEditor {
	return &AccountEditor{
		ID:   ac.ID,
		Name: ui.NewSignal(ac.Name), Email: ui.NewSignal(ac.Email), Secret: ui.NewSignal(""),
		Incoming: newServerDraft(ac.Incoming), Outgoing: newServerDraft(ac.Outgoing),
		SentFolder: ui.NewSignal(ac.SentFolder), ServerSaves: ui.NewSignal(ac.ServerSaves),
		Manual: ui.NewSignal(false), ServersOpen: ui.NewSignal(false), DeliveryOpen: ui.NewSignal(false),
		Error: ui.NewSignal(""),
	}
}

func newAccountDraftEditor() *AccountEditor {
	ed := newAccountEditor(mc.Account{
		Incoming: mc.Endpoint{Port: "993", Security: "TLS"},
		Outgoing: mc.Endpoint{Port: "465", Security: "TLS"},
	})
	return ed
}

func (e *AccountEditor) reset(ac mc.Account) {
	e.Name.Set(ac.Name)
	e.Email.Set(ac.Email)
	e.Secret.Set("")
	e.Incoming.reset(ac.Incoming)
	e.Outgoing.reset(ac.Outgoing)
	e.SentFolder.Set(ac.SentFolder)
	e.ServerSaves.Set(ac.ServerSaves)
	e.Error.Set("")
}

func (e *AccountEditor) applyPreset(p mc.Preset) {
	e.Incoming.setEndpoint(p.Incoming)
	e.Outgoing.setEndpoint(p.Outgoing)
	e.ServerSaves.Set(p.ServerSaves)
}

// AccountEditorFor returns the retained inline editor for ac, creating it
// from the saved configuration the first time the account is selected.
func (s *State) AccountEditorFor(ac mc.Account) *AccountEditor {
	if s.AccountEditors == nil {
		s.AccountEditors = map[string]*AccountEditor{}
	}
	if ed := s.AccountEditors[ac.ID]; ed != nil {
		return ed
	}
	ed := newAccountEditor(ac)
	s.AccountEditors[ac.ID] = ed
	return ed
}

// StartNewAccount adds a draft to the account list if needed and selects it.
func (s *State) StartNewAccount() {
	s.LeaveIdentityEdit()
	if s.NewAccountEditor == nil {
		s.NewAccountEditor = newAccountDraftEditor()
	}
	s.SettingsID.Set(NewAccountID)
}
