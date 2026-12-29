package app

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

// Persist only navigation identifiers. The account's endpoint is represented
// by the same opaque scope as the cache, never by credentials or headers.
type sessionState struct {
	Scope, Folder string
	Sidebar       map[string]bool
	Branches      []view.FolderBranch
	Orders        []view.FolderOrder
	Reading       view.ReadingSession
}

type sessionStore struct {
	path    string
	updates chan sessionState
	done    chan struct{}
}

func (a *app) prepareSession() {
	path := filepath.Join(filepath.Dir(a.store.Path), "session.json")
	a.sessions = &sessionStore{path: path, updates: make(chan sessionState, 1), done: make(chan struct{})}
	go a.sessions.run()
	data, err := os.ReadFile(path)
	var saved sessionState
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return
	}
	scopes := map[string]bool{}
	for _, ac := range a.Config.Peek().Accounts {
		scopes[mailcache.Scope(ac)] = true
	}
	a.FolderOrders.Set(saved.Orders)
	for _, branch := range saved.Branches {
		if scopes[branch.Scope] {
			a.ExpandedFolders.Add(branch)
		}
	}
	for _, ac := range a.Config.Peek().Accounts {
		if expanded, ok := saved.Sidebar[ac.ID]; ok {
			a.Expanded[ac.ID] = ui.NewSignal(expanded)
		}
		if a.Startup.Peek() == view.OpenInbox || a.disk == nil || saved.Scope != mailcache.Scope(ac) {
			continue
		}
		folders := a.directories[ac.ID]
		if saved.Folder == "" || saved.Folder != "INBOX" && !slices.ContainsFunc(folders, func(f mc.Folder) bool { return f.Name == saved.Folder && f.Selectable }) {
			a.Box.Set(&mailbox{Account: ac, Folder: "INBOX", Folders: folders})
			continue
		}
		a.Box.Set(&mailbox{Account: ac, Folder: saved.Folder, Folders: folders})
		r := saved.Reading
		if a.Startup.Peek() == view.ResumeFolder {
			r.Selected = key{}
			r.Cards = nil
			r.Body = view.Position{}
		}
		a.Resume = &r
		a.ExpandedThreads.Replace(r.Expanded...)
		a.Restoring.Set(true)
	}
}

// Restore the page and the selected body as a single local result. No IMAP,
// read receipt or foreground read is started while rehydrating the selection.
func (a *app) restoreReading(host *ui.Context, finish func()) {
	b := *a.Box.Peek()
	revision, id := a.folderRevision[[2]string{b.Account.ID, b.Folder}], a.serial
	selected, disk := a.Resume.Selected, a.disk
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	a.warmReads.Go(func() {
		defer cancel()
		page, err := disk.LoadFolder(ctx, b.Account, b.Folder)
		var body *mc.Message
		if err == nil {
			b.Items, b.More = page.Items, page.More
			if i := b.Find(selected); selected.Validity != 0 && selected.UID != 0 && i >= 0 && b.Items[i].Cached {
				if m, e := disk.Message(ctx, b.Account, b.Folder, b.Items[i]); e == nil {
					body = &m
				}
			}
		}
		host.Post(func() {
			current := a.Box.Peek()
			sameFolder := current.Folder == b.Folder && mailcache.Scope(current.Account) == mailcache.Scope(b.Account)
			unchanged := a.serial == id && a.folderRevision[[2]string{b.Account.ID, b.Folder}] == revision
			if a.Restoring.Peek() && sameFolder && unchanged && a.Search.Peek() == nil && a.Chosen.Peek().UID == 0 {
				b.Account, b.Folders = current.Account, current.Folders
				if err == nil {
					a.publish(&b)
				}
				if selected.UID != 0 && selected.Validity != 0 && b.Find(selected) >= 0 {
					a.resumeKey = selected
					a.Message.Set(body)
					a.Chosen.Set(selected)
				} else {
					a.Resume = nil
				}
			} else {
				a.Resume = nil
			}
			a.Restoring.Set(false)
			finish()
		})
	})
}

func (a *app) sessionSnapshot() sessionState {
	b := a.Box.Get()
	saved := sessionState{Sidebar: map[string]bool{}, Branches: a.ExpandedFolders.Keys(), Orders: a.FolderOrders.Get()}
	for _, ac := range a.Config.Get().Accounts {
		if open := a.Expanded[ac.ID]; open != nil {
			saved.Sidebar[ac.ID] = open.Get()
		}
	}
	if b.Account.ID == "" {
		return saved
	}
	saved.Scope, saved.Folder = mailcache.Scope(b.Account), b.Folder
	r := &saved.Reading
	belongs := func(k key) bool { return k.Box == b.Account.ID && k.Folder == b.Folder && k.UID != 0 }
	if p := a.ListPosition.Get(); belongs(p.Key) {
		r.List = p
	}
	for _, k := range a.ExpandedThreads.Keys() {
		if belongs(k) {
			r.Expanded = append(r.Expanded, k)
		}
	}
	if k := a.Chosen.Get(); belongs(k) {
		r.Selected = k
		if p := a.BodyPosition.Get(); belongs(p.Key) {
			r.Body = p
		}
		r.Cards = a.OpenCards.Get()
	}
	return saved
}

func (a *app) watchSession() {
	store := a.sessions
	if store == nil {
		return
	}
	var last sessionState
	ui.WatchFunc(func() sessionState {
		if a.Restoring.Get() {
			return sessionState{}
		}
		if a.Search.Get() != nil {
			// Preserve the pre-search reading position while sidebar preferences change.
			snapshot := last
			snapshot.Orders = a.FolderOrders.Get()
			snapshot.Branches = a.ExpandedFolders.Keys()
			return snapshot
		}
		last = a.sessionSnapshot()
		return last
	}, func(s, _ sessionState) {
		if s.Sidebar == nil {
			return
		}
		select {
		case <-store.updates:
		default:
		}
		store.updates <- s
	}, nil)
}

// A single writer owns the timer and file. Closing the channel drains the
// latest immutable UI snapshot, including a pending debounce, before exit.
func (s *sessionStore) run() {
	defer close(s.done)
	var pending sessionState
	var timer *time.Timer
	var tick <-chan time.Time
	flush := func() {
		if pending.Sidebar != nil {
			if err := writeSession(s.path, pending); err != nil {
				log.Print("could not save reading session")
			}
			pending = sessionState{}
		}
	}
	for {
		select {
		case state, ok := <-s.updates:
			if !ok {
				if timer != nil {
					timer.Stop()
				}
				flush()
				return
			}
			pending = state
			if timer == nil {
				timer = time.NewTimer(400 * time.Millisecond)
			} else {
				timer.Reset(400 * time.Millisecond)
			}
			tick = timer.C
		case <-tick:
			flush()
			tick = nil
		}
	}
}

func (s *sessionStore) close() { close(s.updates); <-s.done }

func writeSession(path string, s sessionState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
