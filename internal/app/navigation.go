package app

import (
	"context"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/sync"
)

func (a *app) open(ac account.Account, folder string) {
	if a.Locked.Peek() {
		return
	}
	a.openNow(ac, folder)
}

func (a *app) openNow(ac account.Account, folder string) {
	a.stop()
	a.Resume = nil
	a.Restoring.Set(false)
	if expanded := a.Expanded[ac.ID]; expanded != nil {
		expanded.Set(true)
	}
	b := &mailbox{Account: ac, Folder: folder}
	oldBox := a.Box.Peek()
	a.SyncFailed.Set(false)
	hadCached := false
	if cached := a.cache[[2]string{ac.ID, folder}]; cached != nil && (a.disk == nil || ac.Protocol() != account.Gmail && !mail.SharedViews(a.directories[ac.ID])) {
		*b = *cached
		hadCached = true
	}
	// Keep the mailbox snapshot on the account's current configuration so
	// per-account cache settings and prefetch windows take effect immediately.
	b.Account = ac
	b.Folders = a.directories[ac.ID]
	if oldBox.Account.ID == ac.ID && oldBox.Account.Incoming == ac.Incoming && oldBox.Account.Protocol() == ac.Protocol() {
		b.Folders = oldBox.Folders
	}
	a.Chosen.Set(key{})
	a.Message.Set(nil)
	a.Picked.Set(nil)
	a.clearSearch()
	a.Query.Set("")
	a.RefreshRequest.Set(0)
	a.MoreLoading.Set(false)
	a.MoreError.Set("")
	a.Box.Set(b)
	if a.ListScroll != nil {
		a.ListScroll.ScrollTo(0, 0)
	}
	if a.StatusKind.Peek() == statusSyncing || a.StatusKind.Peek() == statusSyncFailed {
		a.setStatus(statusPlain, "就绪")
	}
	if ac.ID == "" {
		return
	}
	if !hadCached {
		// A folder not visited in this window reads SQLite off the UI thread.
		// A frame already in memory is shown without any I/O at all.
		a.loadLocalFolder(ac, folder)
	}
	if a.QueuePending.Peek() > 0 {
		a.kickQueue()
	}
	if a.syncs != nil {
		if oldBox.Account.ID != "" && oldBox.Account.ID != ac.ID {
			a.syncs.SetSelected(oldBox.Account.ID, "")
		}
		a.syncs.SetSelected(ac.ID, folder)
	}
	a.requestFolderSync(ac, folder, false)
	// Label views query SQLite even when the worker skips a fresh folder.
	// A local read alone will never generate a sync completion event.
	if !hadCached && a.syncs.InitialSyncPending(ac.ID, folder) {
		a.setStatus(statusSyncing, "正在同步…")
	}
}

func (a *app) publish(b *mailbox) {
	a.storeCachedSnapshot(b)
	a.Box.Set(b)
	a.reconcileSearch(b)
	if !a.listed(b, a.Chosen.Peek()) {
		a.Chosen.Set(key{})
		a.Message.Set(nil)
		a.Picked.Set(nil)
	}
}

func (a *app) sync(more bool) {
	b := *a.Box.Peek()
	if b.Account.ID == "" || b.Folder == "" || a.Locked.Peek() || a.syncs == nil {
		return
	}
	if more && (!b.More || a.MoreLoading.Peek()) {
		return
	}
	a.SyncFailed.Set(false)
	if more {
		a.MoreError.Set("")
		a.MoreLoading.Set(true)
		a.setStatus(statusSyncing, "加载更早邮件…")
		a.syncs.Request(b.Account.ID, b.Folder, mailsync.Request{
			More: true, Offset: len(b.Items), Keep: len(b.Items), Priority: 3,
		})
		return
	}
	if a.syncs.Stopped() {
		return
	}
	a.refreshSerial++
	a.RefreshRequest.Set(a.refreshSerial)
	a.setStatus(statusSyncing, "同步…")
	a.syncs.Request(b.Account.ID, b.Folder, mailsync.Request{
		Force: true, FoldersForce: true, Keep: len(b.Items), Priority: 3, RefreshID: a.refreshSerial,
	})
}

// Read just the sidebar before creating the window. Message pages still
// load in the background.
func (a *app) restoreFolders() {
	b := *a.Box.Peek()
	if b.Account.ID == "" {
		return
	}
	for _, ac := range a.Config.Peek().Accounts {
		if folders, err := a.disk.Folders(context.Background(), ac); err == nil {
			a.directories[ac.ID] = folders
		}
	}
	b.Folders = a.directories[b.Account.ID]
	a.Box.Set(&b)
}
