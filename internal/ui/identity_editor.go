package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
)

// IdentityEditor is the inline draft of one sender identity. Saved identities
// keep one editor by account and identity ID so switching away does not discard
// unfinished edits; each account has at most one new-identity draft.
type IdentityEditor struct {
	AccountID   string
	ID          string
	Name        *ui.Signal[string]
	Email       *ui.Signal[string]
	SentFolder  *ui.Signal[string]
	ServerSaves *ui.Signal[bool]
	Outgoing    ServerDraft
	Error       *ui.Signal[string]
}

func newIdentityDefaults(id string) account.Identity {
	return account.Identity{AccountID: id, Outgoing: account.Endpoint{Port: "465", Security: "TLS"}}
}

func newIdentityEditor(accountID string, saved *account.Identity) *IdentityEditor {
	item := newIdentityDefaults(accountID)
	if saved != nil {
		item = *saved
	}
	return &IdentityEditor{
		AccountID: accountID, ID: item.ID,
		Name: ui.NewSignal(item.Name), Email: ui.NewSignal(item.Email),
		SentFolder: ui.NewSignal(item.SentFolder), ServerSaves: ui.NewSignal(item.ServerSaves),
		Outgoing: newServerDraft(item.Outgoing), Error: ui.NewSignal(""),
	}
}

func identityEditorKey(accountID, identityID string) string {
	return accountID + "\x00" + identityID
}

// BeginNewIdentity shows a fresh inline identity draft for accountID, resuming
// the account's existing unsaved draft when there is one.
func (s *State) BeginNewIdentity(accountID string) {
	s.beginIdentityEdit(newIdentityEditor(accountID, nil))
}

// BeginEditIdentity opens an existing identity in the account-management pane.
// A retained draft resumes where the user left it.
func (s *State) BeginEditIdentity(saved account.Identity) {
	s.beginIdentityEdit(newIdentityEditor(saved.AccountID, &saved))
}

func (s *State) beginIdentityEdit(ed *IdentityEditor) {
	if s.IdentityEditors == nil {
		s.IdentityEditors = map[string]*IdentityEditor{}
	}
	key := identityEditorKey(ed.AccountID, ed.ID)
	if current := s.IdentityEditors[key]; current != nil {
		ed = current
	} else {
		s.IdentityEditors[key] = ed
	}
	s.ActiveIdentityEditor.Set(ed)
}

// CancelIdentityEdit discards the active draft and returns to the account.
func (s *State) CancelIdentityEdit() {
	ed := s.ActiveIdentityEditor.Peek()
	if ed == nil {
		return
	}
	delete(s.IdentityEditors, identityEditorKey(ed.AccountID, ed.ID))
	s.ActiveIdentityEditor.Set(nil)
}

// LeaveIdentityEdit returns to the account detail while retaining any draft so
// it can be resumed from the identity list.
func (s *State) LeaveIdentityEdit() {
	if s.ActiveIdentityEditor != nil && s.ActiveIdentityEditor.Peek() != nil {
		s.ActiveIdentityEditor.Set(nil)
	}
}

// FinishIdentityEdit closes a successfully saved identity draft.
func (s *State) FinishIdentityEdit(ed *IdentityEditor) {
	if ed == nil {
		return
	}
	delete(s.IdentityEditors, identityEditorKey(ed.AccountID, ed.ID))
	if s.ActiveIdentityEditor != nil && s.ActiveIdentityEditor.Peek() == ed {
		s.ActiveIdentityEditor.Set(nil)
	}
}

func identityDisplayName(ed *IdentityEditor) string {
	if name := strings.TrimSpace(ed.Name.Get()); name != "" {
		return name
	}
	if email := strings.TrimSpace(ed.Email.Get()); email != "" {
		return email
	}
	if ed.ID == "" {
		return "新发件身份"
	}
	return "发件身份"
}
