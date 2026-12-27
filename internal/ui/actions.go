package ui

import (
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// SetupModel is the resolved target of an account or sender-identity form.
// The controller resolves edit/add and preset rules; the UI renders the form.
type SetupModel struct {
	Label   string
	Extra   bool
	Edit    bool
	Account mc.Account
	Target  mc.Account
	Problem string
}

// SetupSubmission contains the completed setup form values.
type SetupSubmission struct {
	Label        string
	Account      mc.Account
	Target       mc.Account
	Name         string
	Email        string
	SentFolder   string
	ServerSaves  bool
	Incoming     mc.Endpoint
	Outgoing     mc.Endpoint
	IMAPPassword string
	SMTPPassword string
}

// PresetSubmission contains the quick-add form values.
type PresetSubmission struct {
	Email  string
	Name   string
	Secret string
}

// Actions are the typed callbacks the UI uses to request application work.
// The UI never holds the application object and background packages never
// import this package.
type Actions struct {
	// Main window and navigation.
	NewMessage           func()
	Sync                 func(more bool)
	RetryQueue           func()
	AbandonQueue         func()
	RetryArchive         func()
	SaveAttachment       func(mc.Attachment)
	ConfirmDiscardInline func()
	DiscardInline        func()
	DiscardDismissed     func()
	OpenFolder           func(mc.Account, string)
	RefreshAccount       func(mc.Account)
	OpenSettings         func(string)
	EnterMode            func(string, string)
	SearchChanged        func(string)
	SelectionChanged     func(Key, Key)
	Read                 func(Key)
	SetSeen              func(Key, bool)
	Move                 func(k Key, dest, role string)
	ReplyInline          func(mode string)
	Forward              func()
	Folders              func(accountID string) []mc.Folder
	SetStatus            func(string)

	// Account and sender forms.
	SetupModel   func(label, initialEmail, initialName string) SetupModel
	SaveSetup    func(SetupSubmission, func())
	AddPreset    func(PresetSubmission, func())
	EditAccount  func(string)
	AddIdentity  func()
	EditIdentity func(string)
	CancelForm   func()

	// Cache settings.
	CacheAvailable    func() bool
	RefreshCacheUsage func()
	QueueCacheSave    func(accountID string)

	// Global sync and autosave settings.
	SaveSyncSettings           func(mc.SyncSettings)
	RestoreDefaultSyncSettings func()

	// Compose windows.
	ComposerSend         func(*Composer, *ui.Context)
	ComposerAddFiles     func(*Composer, *ui.Context)
	ComposerRequestClose func(*Composer)
	ComposerDiscard      func(*Composer)
	ComposerEdited       func(*Composer)
	ComposerClosed       func(*Composer)

	// Theme and lifecycle.
	ApplyTheme func(string)
	Cleanups   []func()
}
