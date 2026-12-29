package mailsync

import (
	"context"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// Event is a typed background result published by the sync coordinator.
// Consumers validate account scope and marshal UI updates to their own thread.
type Event interface {
	isSyncEvent()
}

// FoldersEvent carries a refreshed folder list for an account.
type FoldersEvent struct {
	Account account.Account
	Folders []mail.Folder
}

// UnreadEvent updates only the counts returned by this batch.
type UnreadEvent struct {
	Account account.Account
	Counts  map[string]uint32
}

func (UnreadEvent) isSyncEvent() {}

// FolderListErrorEvent reports a failed folder-list refresh.
type FolderListErrorEvent struct {
	Account account.Account
	Err     error
}

// FolderUnchangedEvent finishes a check without replacing the visible page.
type FolderUnchangedEvent struct {
	Account account.Account
	Folder  string
}

func (FolderUnchangedEvent) isSyncEvent() {}

// FolderUpdateEvent carries a committed page update for one folder.
type FolderUpdateEvent struct {
	Account       account.Account
	Folder        string
	Items         []mail.Summary
	More          bool
	LoadMore      bool
	RefreshID     uint64
	FolderListErr error
}

// FolderErrorEvent reports a failed folder sync.
type FolderErrorEvent struct {
	Account       account.Account
	Folder        string
	Err           error
	LoadMore      bool
	RefreshID     uint64
	FolderListErr error
}

// MessageRef identifies one cached message for prefetch result merging.
type MessageRef struct {
	AccountID string
	Folder    string
	Validity  uint32
	UID       uint32
}

// PrefetchEvent reports which background-downloaded bodies are now available.
// Meta contains the refreshed summaries for those messages when they could be
// loaded back from local storage.
type PrefetchEvent struct {
	Account  account.Account
	Folder   string
	Done     []MessageRef
	Meta     []mail.Summary
	Failed   bool
	Canceled bool
}

func (FoldersEvent) isSyncEvent()         {}
func (FolderListErrorEvent) isSyncEvent() {}
func (FolderUpdateEvent) isSyncEvent()    {}
func (FolderErrorEvent) isSyncEvent()     {}
func (PrefetchEvent) isSyncEvent()        {}

// Queue serializes offline-queue replay with a folder sync. FlushExclusive
// holds the queue's replay lock, flushes pending operations, and invokes next
// before releasing it. The callback receives the account associated with a
// replay failure, if any.
type Queue interface {
	FlushExclusive(ctx context.Context, next func(accountID string, blocked error) error) error
}

// AccountStatusEvent describes the live session and latest successful
// mailbox check. Fetching older pages does not advance LastCheck.
type AccountStatusEvent struct {
	Account                 account.Account
	Connected, Idle, Failed bool
	LastCheck               time.Time
}

func (AccountStatusEvent) isSyncEvent() {}

func (w *accountSyncWorker) reportStatus(ac account.Account) {
	status := AccountStatusEvent{Account: ac, Connected: w.session != nil, Idle: w.idleUsable.Load(), LastCheck: w.lastCheck}
	w.mu.Lock()
	if st := w.states["INBOX"]; st != nil {
		status.Failed = st.lastError != nil
	}
	w.mu.Unlock()
	if status != w.reported {
		w.reported = status
		w.coord.emit(status)
	}
}
