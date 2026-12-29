package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/sync"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

func (a *app) noteGrantFailure(current, source acct.Account, err error) {
	if current.Grant.ID == "" || current.Grant != source.Grant || (!errors.Is(err, oauth.ErrReauthorize) && !errors.Is(err, protocol.ErrAuthFailed)) {
		return
	}
	a.ExpiredGrants.Add(current.Grant.ID)
}

func (a *app) handleSyncEvent(ev mailsync.Event) {
	switch e := ev.(type) {
	case mailsync.AccountStatusEvent:
		a.postSyncUI(func() {
			current, ok := a.currentAccount(e.Account.ID)
			if !ok || current.Grant != e.Account.Grant || storage.Scope(current) != storage.Scope(e.Account) {
				return
			}
			mode := "IMAP 轮询"
			switch {
			case current.Protocol() == acct.Graph:
				mode = "Microsoft Graph 轮询"
			case current.Protocol() == acct.Gmail:
				mode = "Gmail API 轮询"
			case e.Idle:
				mode = "IMAP IDLE"
			case !e.Connected:
				mode = ""
			}
			a.AccountStatus(current).Set(view.SyncStatus{Mode: mode, LastCheck: e.LastCheck, Failed: e.Failed})
		})
	case mailsync.FoldersEvent:
		ac := e.Account
		folders := e.Folders
		a.postSyncUI(func() {
			current, ok := a.currentAccount(ac.ID)
			if !ok || storage.Scope(current) != storage.Scope(ac) {
				return
			}
			a.applyFolders(current, retainUnread(a.directories[current.ID], folders))
		})
	case mailsync.UnreadEvent:
		a.postSyncUI(func() {
			current, ok := a.currentAccount(e.Account.ID)
			if !ok || storage.Scope(current) != storage.Scope(e.Account) {
				return
			}
			a.applyUnread(current, e.Counts)
		})
	case mailsync.FolderListErrorEvent:
		ac, err := e.Account, e.Err
		if err == nil {
			return
		}
		a.postSyncUI(func() {
			current, ok := a.currentAccount(ac.ID)
			if !ok || storage.Scope(current) != storage.Scope(ac) {
				return
			}
			a.noteGrantFailure(current, ac, err)
			if a.Box.Peek().Account.ID == ac.ID {
				a.SyncFailed.Set(true)
				a.setStatus(statusPlain, "文件夹列表刷新失败 · "+err.Error())
			}
		})
	case mailsync.FolderUnchangedEvent:
		a.postSyncUI(func() {
			box := a.Box.Peek()
			if box.Folder == e.Folder && storage.Scope(box.Account) == storage.Scope(e.Account) {
				a.finishInitialSync(statusSyncDone, "同步完成")
			}
		})
	case mailsync.FolderUpdateEvent:
		ac := e.Account
		folder, items, more, loadMore, folderListErr := e.Folder, e.Items, e.More, e.LoadMore, e.FolderListErr
		// Count a complete page on the worker before posting the UI update.
		var unread uint32
		if !more {
			for _, s := range items {
				if !s.Seen {
					unread++
				}
			}
		}
		a.postSyncUI(func() {
			current, ok := a.currentAccount(ac.ID)
			if !ok || storage.Scope(current) != storage.Scope(ac) {
				return
			}
			a.noteGrantFailure(current, ac, folderListErr)
			if !more {
				a.applyUnread(current, map[string]uint32{folder: unread})
			}
			// A completed history pass can change the visible label even
			// if the user switched labels while the request was in flight.
			if box := a.Box.Peek(); (current.Protocol() != acct.IMAP || mail.SharedViews(a.directories[ac.ID])) && box.Account.ID == ac.ID && box.Folder != "" && box.Folder != folder {
				a.folderRevision[[2]string{ac.ID, box.Folder}]++
				a.loadLocalFolder(current, box.Folder)
			}
			if a.showFolder(current, folder, a.directories[current.ID], items, more) {
				a.finishRefresh(e.RefreshID)
				if loadMore {
					a.MoreLoading.Set(false)
				}
				if loadMore || !more {
					a.MoreError.Set("")
				}
				if folderListErr != nil {
					a.SyncFailed.Set(true)
					a.setStatus(statusPlain, "同步完成，"+folderListFailureText(folderListErr))
				} else {
					a.SyncFailed.Set(false)
					a.setStatus(statusSyncDone, "同步完成")
				}
			}
		})
	case mailsync.FolderErrorEvent:
		ac, folder, err, loadMore, folderListErr := e.Account, e.Folder, e.Err, e.LoadMore, e.FolderListErr
		if err == nil {
			return
		}
		a.postSyncUI(func() {
			current, ok := a.currentAccount(ac.ID)
			if !ok || storage.Scope(current) != storage.Scope(ac) {
				return
			}
			a.noteGrantFailure(current, ac, err)
			a.noteGrantFailure(current, ac, folderListErr)
			box := a.Box.Peek()
			if box.Account.ID != ac.ID || box.Folder != folder {
				return
			}
			a.finishRefresh(e.RefreshID)
			detail := err.Error()
			if folderListErr != nil && !strings.Contains(detail, folderListErr.Error()) {
				detail += "；" + folderListFailureText(folderListErr)
			}
			msg := "同步失败 · " + detail
			if loadMore {
				a.MoreLoading.Set(false)
				a.MoreError.Set(detail)
				msg = "加载更早邮件失败 · " + detail
			}
			a.SyncFailed.Set(true)
			a.setStatus(statusSyncFailed, msg)
		})
	case mailsync.PrefetchEvent:
		a.postSyncUI(func() { a.applyPrefetch(e) })
	}
}

// Local reads and quiet checks must never dismiss a manual refresh or paging.
func (a *app) finishInitialSync(kind statusKind, text string) {
	if a.StatusKind.Peek() == statusSyncing && a.RefreshRequest.Peek() == 0 && !a.MoreLoading.Peek() {
		a.setStatus(kind, text)
	}
}

func (a *app) finishRefresh(id uint64) {
	if id != 0 && a.RefreshRequest.Peek() == id {
		a.RefreshRequest.Set(0)
	}
}

func (a *app) applyPrefetch(e mailsync.PrefetchEvent) {
	current, ok := a.currentAccount(e.Account.ID)
	if !ok || storage.Scope(current) != storage.Scope(e.Account) {
		return
	}
	done := make(map[key]bool, len(e.Done))
	for _, ref := range e.Done {
		done[key{Box: ref.AccountID, Folder: ref.Folder, Validity: ref.Validity, UID: ref.UID}] = true
	}
	meta := make(map[key]mail.Summary, len(e.Meta))
	for _, s := range e.Meta {
		meta[key{Box: e.Account.ID, Folder: e.Folder, Validity: s.Validity, UID: uint32(s.UID)}] = s
	}
	apply := func(next *mailbox) bool {
		if len(done) == 0 {
			return false
		}
		next.Items = append([]mail.Summary(nil), next.Items...)
		for j, s := range next.Items {
			k := next.Key(s)
			if !done[k] {
				continue
			}
			next.Items[j].Cached = true
			if m, found := meta[k]; found {
				next.Items[j].Preview = m.Preview
				next.Items[j].HasAttachments = m.HasAttachments
			}
		}
		return true
	}
	box := a.Box.Peek()
	if box.Account.ID == e.Account.ID && box.Folder == e.Folder {
		next := *box
		if apply(&next) {
			a.publish(&next)
		}
	} else if cached := a.cache[[2]string{e.Account.ID, e.Folder}]; cached != nil {
		next := *cached
		if apply(&next) {
			a.storeCachedSnapshot(&next)
		}
	}
	if !e.Canceled && e.Failed && a.StatusKind.Peek() == statusSyncDone {
		a.setStatus(statusPlain, "后台缓存未完成，下次同步时重试")
	}
}

// showFolder publishes a fresh folder snapshot when that folder is visible in
// the window, and otherwise keeps it in the folder cache for a later open.
func (a *app) showFolder(account acct.Account, folder string, folders []mail.Folder, items []mail.Summary, more bool) bool {
	box := a.Box.Peek()
	if box.Account.ID == account.ID && box.Folder == folder {
		next := *box
		next.Account = account
		if folders != nil {
			next.Folders = folders
		}
		next.Items = items
		next.More = more
		a.publish(&next)
		return true
	}
	a.storeCachedSnapshot(&mailbox{Account: account, Folder: folder, Folders: folders, Items: items, More: more})
	return false
}

func folderListFailureText(err error) string {
	if mailsync.IsCacheError(err) {
		return "文件夹列表本地保存失败 · " + err.Error()
	}
	return "文件夹列表刷新失败 · " + err.Error()
}

func (a *app) postSyncUI(update func()) {
	if update == nil {
		return
	}
	if a.Win == nil {
		update()
		return
	}
	a.Win.Post(func() {
		if a.syncs == nil || a.syncs.Stopped() {
			return
		}
		update()
	})
}

// LIST may precede separate STATUS or label-count requests. Only a
// known count (including zero) replaces a badge for an existing folder.
func retainUnread(previous, incoming []mail.Folder) []mail.Folder {
	if len(previous) == 0 {
		return incoming
	}
	known := make(map[string]uint32, len(previous))
	for _, f := range previous {
		if f.Selectable && f.CountKnown {
			known[f.Name] = f.Unseen
		}
	}
	// The worker may still be persisting its original directory snapshot.
	next := slices.Clone(incoming)
	for i, f := range next {
		if n, ok := known[f.Name]; ok && f.Selectable && !f.CountKnown {
			next[i].Unseen, next[i].CountKnown = n, true
		}
	}
	return next
}

func (a *app) applyUnread(ac acct.Account, counts map[string]uint32) {
	fs := slices.Clone(a.directories[ac.ID])
	changed := false
	for i, f := range fs {
		if n, ok := counts[f.Name]; ok && f.Selectable && (!f.CountKnown || f.Unseen != n) {
			fs[i].Unseen = n
			fs[i].CountKnown = true
			changed = true
		}
	}
	if changed {
		a.applyFolders(ac, fs)
	}
}

func (a *app) applyFolders(ac acct.Account, folders []mail.Folder) {
	a.directories[ac.ID] = folders
	for k, cached := range a.cache {
		if k[0] != ac.ID {
			continue
		}
		next := *cached
		next.Account = ac
		next.Folders = folders
		a.cache[k] = &next
	}
	box := a.Box.Peek()
	if box.Account.ID != ac.ID {
		a.DirectoryRevision.Set(a.DirectoryRevision.Peek() + 1)
		return
	}
	next := *box
	next.Account = ac
	next.Folders = folders
	// Directory metadata must not cache an empty placeholder or invalidate
	// the message page still loading from SQLite.
	a.Box.Set(&next)
}

func (a *app) storeCachedSnapshot(b *mailbox) {
	if b == nil || b.Account.ID == "" || b.Folder == "" {
		return
	}
	if len(a.cache) >= 12 {
		clear(a.cache)
	}
	if b.Folders != nil {
		a.directories[b.Account.ID] = b.Folders
	}
	k := [2]string{b.Account.ID, b.Folder}
	a.cache[k] = b
	a.folderRevision[k]++
}

func (a *app) requestFolderSync(ac acct.Account, folder string, force bool) {
	if a.syncs == nil || ac.ID == "" || folder == "" {
		return
	}
	keep := 0
	if box := a.Box.Peek(); box.Account.ID == ac.ID && box.Folder == folder {
		keep = len(box.Items)
	}
	priority := 2
	if force {
		priority = 3
	}
	a.syncs.Request(ac.ID, folder, mailsync.Request{
		Force: force, FoldersForce: force, Keep: keep, Priority: priority,
	})
}

func (a *app) loadLocalFolder(ac acct.Account, folder string) {
	if a.disk == nil {
		return
	}
	k := [2]string{ac.ID, folder}
	revision := a.folderRevision[k]
	window := a.Win
	application := a
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		// Read-only SQLite access is intentionally not serialized behind a
		// network refresh's replay lock: an in-memory-miss navigation still
		// shows the cached page promptly while another folder is syncing.
		page, err := application.disk.LoadFolder(ctx, ac, folder)
		update := func() {
			if application.syncs != nil && application.syncs.Stopped() {
				return
			}
			if application.folderRevision[k] != revision {
				return
			}
			current, ok := application.currentAccount(ac.ID)
			if !ok || storage.Scope(current) != storage.Scope(ac) {
				return
			}
			if err != nil {
				if box := application.Box.Peek(); box.Account.ID == ac.ID && box.Folder == folder {
					application.LocalFolderLoading.Set(false)
				}
				return
			}
			folders := application.directories[ac.ID]
			if folders == nil && page.Folders != nil {
				folders = page.Folders
			}
			if application.showFolder(current, folder, folders, page.Items, page.More) && page.HasBaseline && !page.More {
				application.finishInitialSync(statusPlain, "就绪")
			}
		}
		if window == nil {
			update()
		} else {
			window.Post(update)
		}
	}()
}
