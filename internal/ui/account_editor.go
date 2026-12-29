package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
)

// NewAccountID selects the unsaved account draft in the account-management
// window. Real account IDs are generated hex strings, so this value cannot
// collide with a stored account.
const NewAccountID = "\x00new"

// ServerDraft holds editable IMAP or SMTP fields for an account or identity.
type ServerDraft struct {
	Host, Port, Security, Username, Password *ui.Signal[string]
}

func newServerDraft(ep account.Endpoint) ServerDraft {
	return ServerDraft{
		Host: ui.NewSignal(ep.Host), Port: ui.NewSignal(ep.Port), Security: ui.NewSignal(ep.Security),
		Username: ui.NewSignal(ep.Username), Password: ui.NewSignal(""),
	}
}

func (f ServerDraft) setEndpoint(ep account.Endpoint) {
	f.Host.Set(ep.Host)
	f.Port.Set(ep.Port)
	f.Security.Set(ep.Security)
	f.Username.Set(ep.Username)
}

func (f ServerDraft) reset(ep account.Endpoint) {
	f.setEndpoint(ep)
	f.Password.Set("")
}

func (f ServerDraft) endpoint(email string) account.Endpoint {
	return ui.Untrack(func() account.Endpoint { return f.currentEndpoint(email) })
}

func (f ServerDraft) currentEndpoint(email string) account.Endpoint {
	username := strings.TrimSpace(f.Username.Get())
	if username == "" {
		username = email
	}
	return account.Endpoint{
		Host: strings.TrimSpace(f.Host.Get()), Port: strings.TrimSpace(f.Port.Get()),
		Username: username, Security: f.Security.Get(),
	}
}

// AccountEditor is the inline draft of one mailbox account. Saved accounts
// keep one editor by account ID, so switching the left selection does not
// discard unfinished edits; the new-account draft uses a single editor.
type AccountEditor struct {
	MicrosoftConnection *ui.Signal[string]
	GoogleConnection    *ui.Signal[string]
	Upgrade             *ui.Signal[bool]
	ID                  string
	Name                *ui.Signal[string]
	Email               *ui.Signal[string]
	Secret              *ui.Signal[string]
	Incoming            ServerDraft
	Outgoing            ServerDraft
	SentFolder          *ui.Signal[string]
	ServerSaves         *ui.Signal[bool]
	Manual              *ui.Signal[bool]
	ServersOpen         *ui.Signal[bool]
	DeliveryOpen        *ui.Signal[bool]
	Error               *ui.Signal[string]
}

const (
	graphOption    = "Microsoft Graph（推荐）"
	gmailAPIOption = "Gmail API（推荐）"
	imapOption     = "IMAP + SMTP"
)

func microsoftOption(ac account.Account) string {
	if ac.ID != "" && ac.Protocol() != account.Graph {
		return imapOption
	}
	return graphOption
}

func googleOption(ac account.Account) string {
	if ac.ID != "" && ac.Protocol() != account.Gmail {
		return imapOption
	}
	return gmailAPIOption
}

func googleProtocol(option string) account.Protocol {
	if option == imapOption {
		return account.IMAP
	}
	return account.Gmail
}

func newAccountEditor(ac account.Account) *AccountEditor {
	return &AccountEditor{
		ID: ac.ID, Upgrade: ui.NewSignal(false), MicrosoftConnection: ui.NewSignal(microsoftOption(ac)), GoogleConnection: ui.NewSignal(googleOption(ac)),
		Name: ui.NewSignal(ac.Name), Email: ui.NewSignal(ac.Email), Secret: ui.NewSignal(""),
		Incoming: newServerDraft(ac.Incoming), Outgoing: newServerDraft(ac.Outgoing),
		SentFolder: ui.NewSignal(ac.SentFolder), ServerSaves: ui.NewSignal(ac.ServerSaves),
		Manual: ui.NewSignal(false), ServersOpen: ui.NewSignal(false), DeliveryOpen: ui.NewSignal(false),
		Error: ui.NewSignal(""),
	}
}

func newAccountDraftEditor() *AccountEditor {
	return newAccountEditor(newAccountDefaults())
}

func newAccountDefaults() account.Account {
	return account.Account{
		Incoming: account.Endpoint{Port: "993", Security: "TLS"},
		Outgoing: account.Endpoint{Port: "465", Security: "TLS"},
	}
}

func (e *AccountEditor) reset(ac account.Account) {
	e.Upgrade.Set(false)
	e.MicrosoftConnection.Set(microsoftOption(ac))
	e.GoogleConnection.Set(googleOption(ac))
	e.Name.Set(ac.Name)
	e.Email.Set(ac.Email)
	e.Secret.Set("")
	e.Incoming.reset(ac.Incoming)
	e.Outgoing.reset(ac.Outgoing)
	e.SentFolder.Set(ac.SentFolder)
	e.ServerSaves.Set(ac.ServerSaves)
	e.Error.Set("")
}

func (e *AccountEditor) applyPreset(p account.Preset) {
	e.Incoming.setEndpoint(p.Incoming)
	e.Outgoing.setEndpoint(p.Outgoing)
	e.ServerSaves.Set(p.ServerSaves)
}

func (f ServerDraft) changed(ep account.Endpoint) bool {
	return strings.TrimSpace(f.Host.Get()) != ep.Host || strings.TrimSpace(f.Port.Get()) != ep.Port ||
		f.Security.Get() != ep.Security || strings.TrimSpace(f.Username.Get()) != ep.Username || f.Password.Get() != ""
}

func (e *AccountEditor) serverChanged(ac account.Account) bool {
	return strings.TrimSpace(e.Email.Get()) != ac.Email || e.Incoming.changed(ac.Incoming) || e.Outgoing.changed(ac.Outgoing)
}

func (e *AccountEditor) needsAuthorization(ac account.Account) bool {
	return e.Upgrade.Get() || e.connectionChanged(ac)
}

func (e *AccountEditor) connectionChanged(ac account.Account) bool {
	return e.MicrosoftConnection.Get() != microsoftOption(ac) || e.GoogleConnection.Get() != googleOption(ac)
}

func (e *AccountEditor) validationMessage(saved account.Account) string {
	if saved.ID == "" || saved.Grant.ID != "" || e.Upgrade.Get() || !e.serverChanged(saved) {
		return ""
	}
	item := saved
	item.Email = strings.TrimSpace(e.Email.Get())
	item.Incoming = e.Incoming.currentEndpoint(item.Email)
	item.Outgoing = e.Outgoing.currentEndpoint(item.Email)
	if err := item.ValidatePasswordEdit(saved, e.Incoming.Password.Get() != "", e.Outgoing.Password.Get() != ""); err != nil {
		return err.Error()
	}
	return ""
}

func (e *AccountEditor) changed(ac account.Account) bool {
	return e.needsAuthorization(ac) || strings.TrimSpace(e.Name.Get()) != ac.Name || e.serverChanged(ac) ||
		strings.TrimSpace(e.SentFolder.Get()) != ac.SentFolder || e.ServerSaves.Get() != ac.ServerSaves || e.Secret.Get() != ""
}

// AccountChanges includes drafts retained while another mailbox is selected.
func (s *State) AccountChanges() bool {
	return ui.Untrack(func() bool {
		cfg := s.Config.Get()
		for _, ac := range cfg.Accounts {
			if ed := s.AccountEditors[ac.ID]; ed != nil && ed.changed(ac) {
				return true
			}
		}
		if ed := s.NewAccountEditor; ed != nil && ed.changed(newAccountDefaults()) {
			return true
		}
		for _, ed := range s.IdentityEditors {
			item := newIdentityDefaults(ed.AccountID)
			for _, saved := range cfg.Identities {
				if ed.ID == saved.ID && ed.AccountID == saved.AccountID {
					item = saved
					break
				}
			}
			if strings.TrimSpace(ed.Name.Get()) != item.Name || strings.TrimSpace(ed.Email.Get()) != item.Email ||
				strings.TrimSpace(ed.SentFolder.Get()) != item.SentFolder || ed.ServerSaves.Get() != item.ServerSaves || ed.Outgoing.changed(item.Outgoing) {
				return true
			}
		}
		return false
	})
}

// AccountEditorFor returns the retained inline editor for ac, creating it
// from the saved configuration the first time the account is selected.
func (s *State) AccountEditorFor(ac account.Account) *AccountEditor {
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
