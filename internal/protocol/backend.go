package protocol

import (
	"context"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// RemoteIDs projects opaque provider IDs into the local numeric row keys
// used by the offline queue and UI. The projection must survive row removal.
type RemoteIDs interface {
	LocalID(context.Context, account.Account, string) (uint32, error)
	RemoteID(context.Context, account.Account, uint32) (string, error)
}

// Backend owns the default submission route and the mailbox. Independent
// sender identities always submit over SMTP, then archive via the mailbox.
type Backend interface {
	Open(context.Context) (MailboxSession, error)
	Raw(context.Context, string, mail.Summary) ([]byte, error)
	Seen(context.Context, string, mail.Summary, bool) error
	Move(context.Context, string, mail.Summary, string) error
	Submit(context.Context, account.Identity, mail.Draft) (Delivery, error)
	Archive(context.Context, account.Identity, []byte, bool) error
}

type LabelEditor interface {
	SetLabel(context.Context, mail.Summary, string, bool) error
}

// RemoteSearcher is opt-in. Typing in the search box never sends a query.
type RemoteSearcher interface {
	Search(context.Context, string, string) (FolderPage, error)
}

type PageRequest struct {
	Cursor        string // Account baseline already reconciled before listing another label.
	Offset, Limit uint32
	Token         string
}

type MailboxSession interface {
	Close() error
	Folders(context.Context) ([]mail.Folder, error)
	Page(context.Context, string, PageRequest) (FolderPage, error)
	Sync(context.Context, string, SyncState, uint32) (SyncChanges, error)
	ReadMessages(context.Context, string, []mail.Summary, func(mail.Summary, mail.Message, error)) error
	PrefetchWithYield(context.Context, string, []mail.Summary, func(mail.Summary, []byte) error, func() bool) error
}

// Optional capabilities keep IMAP-specific probes and IDLE out of API adapters.
type StatusSession interface {
	SupportsCondStore() bool
	Status(context.Context, string) (FolderStatus, error)
	FoldersWithStatus(context.Context) ([]mail.Folder, map[string]FolderStatus, bool, error)
}
type IdleSession interface {
	SupportsIdle() bool
	Selected() string
	SelectReadOnly(context.Context, string) error
	Idle(context.Context, <-chan struct{}, time.Duration) (bool, error)
	TakePendingEvent() bool
}

// UnreadSession supplies exact message counts for a small batch of folders
// whose directory listing omitted counts. Missing entries remain unknown.
type UnreadSession interface {
	UnreadCounts(context.Context, []string) map[string]uint32
}

// SyncState identifies the cached messages of one folder at a UIDVALIDITY.
type SyncState struct {
	NeedsPage        bool // Account history exists but this label has no pagination baseline.
	Validity         uint32
	UIDNext          mail.LocalID
	HighestModSeq    uint64
	Cursor, NextPage string
	UIDs             []mail.LocalID
	HeaderUIDs       []mail.LocalID
}

// SyncChanges describes what an incremental refresh found. Full asks the
// caller to reload the newest page instead: the folder's UIDVALIDITY changed
// or more than limit messages are new. Existing holds the seen flag for every
// cached UID still present; Removed lists cached UIDs that vanished.
type SyncChanges struct {
	Validity         uint32
	ResetFolder      bool // Rebuild a single folder after its delta token expires.
	Full             bool
	More             bool
	Added            []mail.Summary
	Existing         map[mail.LocalID]bool
	Removed          []mail.LocalID
	UIDNext          mail.LocalID
	HighestModSeq    uint64
	Cursor, NextPage string
	FullPage         *FolderPage
	Headers          map[mail.LocalID]mail.HeaderUpdate
}

// FolderStatus is the mailbox metadata returned by STATUS or LIST-STATUS.
// UIDNEXT alone is not sufficient to prove flags unchanged; callers must also
// require a reliable UIDVALIDITY and nonzero HIGHESTMODSEQ as appropriate.
type FolderStatus struct {
	Validity      uint32
	UIDNext       mail.LocalID
	NumMessages   uint32
	NumUnseen     uint32
	HighestModSeq uint64
}

// FolderPage is a read-only page plus the mailbox synchronization metadata
// observed when the page was selected.
type FolderPage struct {
	Cursor, NextPage string
	Validity         uint32
	UIDNext          mail.LocalID
	HighestModSeq    uint64
	Items            []mail.Summary
	More             bool
}

type Delivery struct {
	Accepted bool
	Raw      []byte
}

type GmailIMAPPage struct {
	Validity uint32
	Source   string
	Items    []mail.Summary
	More     bool
	Depth    int
}

// GmailIMAPSession exposes shared views without coupling scheduling to the IMAP client.
type GmailIMAPSession interface {
	HasGmailExtension() bool
	GmailListReady() bool
	GmailSource(string) string
	GmailPage(context.Context, string, int, []mail.Summary) (GmailIMAPPage, error)
}
