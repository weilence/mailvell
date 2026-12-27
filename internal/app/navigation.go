package app

import (
	"context"

	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailsync"
)

func (a *app) open(ac mc.Account, folder string) { a.openFolder(ac, folder, false) }

func (a *app) openForced(ac mc.Account, folder string) { a.openFolder(ac, folder, true) }

func (a *app) openFolder(ac mc.Account, folder string, force bool) {
	if a.Locked.Peek() {
		return
	}
	if a.Inline.Peek() != nil {
		a.askDiscardInline(func() { a.openNow(ac, folder, force) })
		return
	}
	a.openNow(ac, folder, force)
}

func (a *app) openNow(ac mc.Account, folder string, force bool) {
	a.stop()
	if expanded := a.Expanded[ac.ID]; expanded != nil {
		expanded.Set(true)
	}
	b := &mailbox{Account: ac, Folder: folder}
	oldBox := a.Box.Peek()
	a.SyncFailed.Set(false)
	hadCached := false
	if cached := a.cache[[2]string{ac.ID, folder}]; cached != nil {
		*b = *cached
		hadCached = true
	}
	// Keep the mailbox snapshot on the account's current configuration so
	// per-account cache settings and prefetch windows take effect immediately.
	b.Account = ac
	b.Folders = a.directories[ac.ID]
	if oldBox.Account.ID == ac.ID && oldBox.Account.Incoming == ac.Incoming {
		b.Folders = oldBox.Folders
	}
	a.Chosen.Set(key{})
	a.Message.Set(nil)
	a.Picked.Set(nil)
	a.clearSearch()
	a.Query.Set("")
	a.Box.Set(b)
	if a.ListScroll != nil {
		a.ListScroll.ScrollTo(0, 0)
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
	a.requestFolderSync(ac, folder, force)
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
	if inlineUI := a.Inline.Peek(); inlineUI != nil && !a.listed(b, inlineUI.Target) {
		inline := a.uiComposer(inlineUI)
		a.Inline.Set(nil)
		if inline != nil && inline.dirty() {
			inline.Inline = false
			inline.Target = key{}
			inline.Recovered = true
			inline.Editor.MarkRecovered()
			inline.originInline = true
			inline.RecoveryInfo.Set("原邮件已不在当前列表，已恢复为独立写信窗口。")
			a.openComposer(inline)
		} else if inline != nil {
			inline.Discard()
		}
	}
}

func (a *app) sync(more bool) {
	b := *a.Box.Peek()
	if b.Account.ID == "" || a.Locked.Peek() {
		return
	}
	if a.syncs == nil {
		return
	}
	a.SyncFailed.Set(false)
	a.setStatus(statusSyncing, "同步…")
	if more {
		a.syncs.Request(b.Account.ID, b.Folder, mailsync.Request{
			More: true, Offset: len(b.Items), Keep: len(b.Items), Priority: 3,
		})
		return
	}
	a.requestFolderSync(b.Account, b.Folder, true)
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
