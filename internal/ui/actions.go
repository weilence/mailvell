package ui

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type ReaderFactory func() (*mygo.WebView, error)

// AccountSubmission carries the values of an inline account editor to the
// application layer. Editor reports failures back into the same form.
type AccountSubmission struct {
	RefreshOnly  bool
	Provider     oauth.Provider
	Protocol     account.Protocol
	Editor       *AccountEditor
	ID           string
	Name         string
	Email        string
	SentFolder   string
	ServerSaves  bool
	Incoming     account.Endpoint
	Outgoing     account.Endpoint
	IMAPPassword string
	SMTPPassword string
	PresetSecret string
	QuickPreset  bool
}

// IdentitySubmission carries the values of an inline sender-identity editor.
// Editor reports failures back into the same pane.
type IdentitySubmission struct {
	Editor       *IdentityEditor
	AccountID    string
	ID           string
	Name         string
	Email        string
	SentFolder   string
	ServerSaves  bool
	Outgoing     account.Endpoint
	SMTPPassword string
}

// Actions are the typed callbacks the UI uses to request application work.
// The UI never holds the application object and background packages never
// import this package.
type Actions struct {
	// Main window and navigation.
	NewMessage        func()
	OpenLocalDraft    func(string)
	Sync              func(more bool)
	RetryQueue        func()
	AbandonQueue      func()
	RetryArchive      func()
	SaveAttachment    func(mail.Attachment)
	SaveAttachments   func([]mail.Attachment)
	SaveAttachmentZIP func([]mail.Attachment)
	CopyMIME          func(Key)
	NewReaderView     ReaderFactory
	ImageStore        func() mailhtml.ImageStore
	ClearRemoteImages func(string)
	SaveImageMode     func(string, string, mc.ExternalResources, *ui.Signal[string])
	SetTrackerSource  func(mc.TrackerSource, bool)
	SetImageSender    func(string, string, bool)
	GrantImages       func(Key, string)
	SaveImageProxy    func(mc.ImageProxySettings, *ui.Signal[string])
	OpenFolder        func(account.Account, string)
	OpenSettings      func()
	OpenAccounts      func(string)
	AddAccount        func()
	CloseSettings     func()
	CloseAccounts     func()
	DiscardAccounts   func()
	SearchChanged     func(string)
	SearchRemote      func(string)
	SelectionChanged  func(Key, Key)
	Read              func(Key)
	LoadThread        ThreadLoader
	LoadCachedThread  ThreadLoader
	SetSeen           func(Key, bool)
	MarkMany          func([]Key, bool, func())
	ThreadSeen        func(Key)
	SetLabel          func(Key, string, bool)
	Move              func(k Key, dest, role string)
	Respond           func(Key, *mail.Message, string)
	RespondInline     func(Key, *mail.Message, string)
	Folders           func(accountID string) []mail.Folder

	// Inline account and sender-identity editors.
	CancelAuthorization func()
	DeleteAccount       func(*AccountEditor, bool)
	DiscoverAccounts    func()
	TransferAccounts    func(bool, string, string)
	RestoreAccounts     func(*Recovery, []account.Account)
	SaveAccount         func(AccountSubmission, func())
	SaveIdentity        func(IdentitySubmission, func())

	// Cache settings.
	PlainStorage      bool
	SetCLI            func(*mc.CLIGrant, bool)
	SwitchEncryption  func()
	CacheAvailable    func() bool
	RefreshCacheUsage func()
	QueueCacheSave    func(accountID string)

	// Global sync and autosave settings.
	SaveSyncSettings           func(mc.SyncSettings)
	RestoreDefaultSyncSettings func()

	// Theme and lifecycle.
	ApplyTheme func(string)
	Cleanups   []func()
}

// ThreadLoader delivers individual messages without changing read flags.
type ThreadLoader func(context.Context, []Key, func(Key, *mail.Message, error))
