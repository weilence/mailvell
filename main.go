package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type key struct {
	Box, Folder   string
	Validity, UID uint32
}

type row struct {
	mc.Summary
	Key   key
	Depth int
}

type mailbox struct {
	Account mc.Account
	Folder  string
	Folders []mc.Folder
	Items   []mc.Summary
	More    bool
}

func (b mailbox) key(s mc.Summary) key { return key{b.Account.ID, b.Folder, s.Validity, uint32(s.UID)} }
func (b mailbox) find(k key) int {
	for j, s := range b.Items {
		if b.key(s) == k {
			return j
		}
	}
	return -1
}

// Put replies directly below their parent, keeping newest conversations first.
// Message IDs are untrusted and may be duplicated or cyclic.
func (b mailbox) rows() []row {
	ids := map[string]int{}
	for j, s := range b.Items {
		if s.MessageID != "" {
			ids[s.MessageID] = j
		}
	}
	children := map[int][]int{}
	parents := map[int]int{}
	for j, s := range b.Items {
		if p, ok := ids[s.Parent]; ok && p != j {
			parents[j] = p
			children[p] = append(children[p], j)
		}
	}
	done := map[int]bool{}
	out := []row{}
	var visit func(int, int)
	visit = func(j, d int) {
		if done[j] {
			return
		}
		done[j] = true
		s := b.Items[j]
		out = append(out, row{s, b.key(s), d})
		for _, n := range children[j] {
			visit(n, min(4, d+1))
		}
	}
	for j := range b.Items {
		if done[j] {
			continue
		}
		p := j
		for n := 0; n < len(b.Items); n++ {
			v, ok := parents[p]
			if !ok {
				break
			}
			p = v
		}
		visit(p, 0)
	}
	return out
}

type app struct {
	sideWidth, listWidth *ui.Signal[float32]
	settingsID           *ui.Signal[string]
	back                 string
	expanded             map[string]*ui.Signal[bool]
	directories          map[string][]mc.Folder
	syncFailed           *ui.Signal[bool]
	disk                 *mailcache.Cache
	diskFailure          bool
	cancelPrefetch       context.CancelFunc
	store                mc.Store
	client               mc.Client
	config               *ui.Signal[*mc.Config]
	box                  *ui.Signal[*mailbox]
	chosen               *ui.Signal[key]
	message              *ui.Signal[*mc.Message]
	status, mode, query  *ui.Signal[string]
	search               *ui.Signal[*searchView]
	searchScroll         *ui.ScrollState
	searchSerial         int
	searchCancel         context.CancelFunc
	searchCache          func(context.Context, mc.Account, string, string, int) (mailcache.SearchResult, error)
	picked               *ui.Signal[*mc.Summary]
	locked               *ui.Signal[bool]
	cancel               context.CancelFunc
	serial               int
	cache                map[[2]string]*mailbox
	editID               string
	pending              *ui.Signal[*copyJob]
	inline               *ui.Signal[*composer]
	discard              *ui.Signal[bool]
	discardAction        func()
	allowMainClose       bool
	readerScroll         *ui.ScrollState
	listScroll           *ui.ScrollState
	density              *ui.Signal[string]
	appearance           *ui.Signal[string]
	textSize             *ui.Signal[string]
	prefsOpen            *ui.Signal[bool]
	storageOpen          *ui.Signal[bool]
	cachePanels          map[string]*cachePanel
	cacheQueue           []string
	cacheSaving          bool
	cacheUsageSerial     int
	cacheUsageCancel     context.CancelFunc
	applyTheme           func(string)
	deliverMail          func(context.Context, mc.Account, mc.Identity, mc.Draft) (string, []byte, error, error)
	openComposer         func(*composer)
	composers            []*composer
	draftMu              sync.Mutex
	draftQueue           []draftJob
	draftWake            chan struct{}
	draftDone            chan struct{}
	draftClosed          bool
	draftStopOnce        sync.Once
	draftsLoaded         bool
	saveDraft            func(context.Context, mailcache.Draft) (mailcache.Draft, error)
	deleteDraft          func(context.Context, string) error
	queuePending         *ui.Signal[int]
	queueFailed          *ui.Signal[int]
	queueReason          *ui.Signal[string]
	queueWait            *ui.Signal[string]
	queueMu              sync.Mutex
	queueCtx             context.Context
	queueCancel          context.CancelFunc
	queueWake            chan struct{}
	queueDone            chan struct{}
	queueOnce            sync.Once
	queueStarted         atomic.Bool
	queueCfg             atomic.Pointer[mc.Config]
	win                  *ui.Context
}

type copyJob struct {
	id       string
	next     *copyJob
	account  mc.Account
	identity mc.Identity
	raw      []byte
}

func newApp(st mc.Store, c mc.Config) *app {
	b := &mailbox{Folder: "INBOX"}
	if len(c.Accounts) > 0 {
		b.Account = c.Accounts[0]
	}
	a := &app{
		sideWidth:    ui.NewSignal(float32(defaultSide)),
		listWidth:    ui.NewSignal(float32(defaultList)),
		settingsID:   ui.NewSignal(""),
		expanded:     make(map[string]*ui.Signal[bool]),
		directories:  make(map[string][]mc.Folder),
		syncFailed:   ui.NewSignal(false),
		store:        st,
		client:       mc.Client{Secrets: st.Secrets},
		config:       ui.NewSignal(&c),
		box:          ui.NewSignal(b),
		chosen:       ui.NewSignal(key{}),
		message:      ui.NewSignal[*mc.Message](nil),
		status:       ui.NewSignal("就绪"),
		mode:         ui.NewSignal(""),
		query:        ui.NewSignal(""),
		search:       ui.NewSignal[*searchView](nil),
		picked:       ui.NewSignal[*mc.Summary](nil),
		locked:       ui.NewSignal(false),
		cache:        map[[2]string]*mailbox{},
		pending:      ui.NewSignal[*copyJob](nil),
		inline:       ui.NewSignal[*composer](nil),
		discard:      ui.NewSignal(false),
		listScroll:   ui.NewScrollState(),
		searchScroll: ui.NewScrollState(),
		density:      ui.NewSignal(defaultDensity),
		appearance:   ui.NewSignal(defaultAppearance),
		textSize:     ui.NewSignal(defaultTextSize),
		prefsOpen:    ui.NewSignal(false),
		storageOpen:  ui.NewSignal(false),
		cachePanels:  map[string]*cachePanel{},
		queuePending: ui.NewSignal(0),
		queueFailed:  ui.NewSignal(0),
		queueReason:  ui.NewSignal(""),
		queueWait:    ui.NewSignal(""),
		queueWake:    make(chan struct{}, 1),
		queueDone:    make(chan struct{}),
	}
	a.queueCtx, a.queueCancel = context.WithCancel(context.Background())
	cp := c
	a.queueCfg.Store(&cp)
	a.applyTheme = func(v string) {
		if mygo.App.IsReady() {
			mygo.Theme.SetSource(themeSource(v))
		}
	}
	a.deliverMail = a.deliverMessage
	a.openComposer = a.showComposeWindow
	a.draftWake = make(chan struct{}, 1)
	a.draftDone = make(chan struct{})
	a.saveDraft = func(ctx context.Context, d mailcache.Draft) (mailcache.Draft, error) {
		if a.disk == nil {
			return mailcache.Draft{}, errors.New("本地缓存不可用")
		}
		return a.disk.SaveDraft(ctx, d)
	}
	a.deleteDraft = func(ctx context.Context, id string) error {
		if a.disk == nil {
			return errors.New("本地缓存不可用")
		}
		return a.disk.DeleteDraft(ctx, id)
	}
	go a.runDraftWorker()
	return a
}

func (a *app) stop() {
	a.serial++
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

// Browse requests supersede one another. Mutations hold the UI lock until
// their completion so navigation cannot hide a delivery or move result.
func (a *app) run(label string, lock bool, work func(context.Context) (func(), error)) {
	a.runProgress(label, lock, func(ctx context.Context, _ func(func())) (func(), error) { return work(ctx) })
}
func (a *app) runProgress(label string, lock bool, work func(context.Context, func(func())) (func(), error)) {
	if a.locked.Peek() {
		return
	}
	a.stop()
	id := a.serial
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	a.cancel = cancel
	a.status.Set(label + "…")
	a.locked.Set(lock)
	c := ui.Current()
	go func() {
		defer cancel()
		post := func(update func()) {
			c.Post(func() {
				if a.serial == id {
					update()
				}
			})
		}
		apply, err := work(ctx, post)
		c.Post(func() {
			if id != a.serial {
				return
			}
			a.cancel = nil
			a.locked.Set(false)
			if label == "同步" {
				a.syncFailed.Set(err != nil)
			}
			if err != nil {
				a.status.Set(label + "失败 · " + err.Error())
				return
			}
			a.status.Set(label + "完成")
			if apply != nil {
				apply()
			}
		})
	}()
}

func (a *app) open(ac mc.Account, folder string) {
	if a.locked.Peek() {
		return
	}
	if a.inline.Peek() != nil {
		a.askDiscardInline(func() { a.openNow(ac, folder) })
		return
	}
	a.openNow(ac, folder)
}

func (a *app) openNow(ac mc.Account, folder string) {
	if expanded := a.expanded[ac.ID]; expanded != nil {
		expanded.Set(true)
	}
	b := &mailbox{Account: ac, Folder: folder}
	a.syncFailed.Set(false)
	if cached := a.cache[[2]string{ac.ID, folder}]; cached != nil {
		*b = *cached
	}
	// Keep the mailbox snapshot on the account's current configuration so
	// per-account cache settings and prefetch windows take effect immediately.
	b.Account = ac
	b.Folders = a.directories[ac.ID]
	if old := a.box.Peek(); old.Account.ID == ac.ID && old.Account.Incoming == ac.Incoming {
		b.Folders = old.Folders
	}
	a.chosen.Set(key{})
	a.message.Set(nil)
	a.picked.Set(nil)
	a.clearSearch()
	a.query.Set("")
	a.box.Set(b)
	if a.listScroll != nil {
		a.listScroll.ScrollTo(0, 0)
	}
	a.sync(false)
}

func (a *app) publish(b *mailbox) {
	a.directories[b.Account.ID] = b.Folders
	if len(a.cache) >= 12 {
		clear(a.cache)
	}
	a.cache[[2]string{b.Account.ID, b.Folder}] = b
	a.box.Set(b)
	a.reconcileSearch(b)
	if !a.listed(b, a.chosen.Peek()) {
		a.chosen.Set(key{})
		a.message.Set(nil)
		a.picked.Set(nil)
	}
	if inline := a.inline.Peek(); inline != nil && !a.listed(b, inline.target) {
		a.inline.Set(nil)
		if inline.dirty() {
			inline.inline = false
			inline.target = key{}
			inline.recovered = true
			inline.originInline = true
			inline.recoveryInfo.Set("原邮件已不在当前列表，已恢复为独立写信窗口。")
			a.openComposer(inline)
		} else {
			inline.discardLocalDraft()
		}
	}
}

func (b *mailbox) appendPage(items []mc.Summary) error {
	if len(b.Items) > 0 && len(items) > 0 && items[0].Validity != b.Items[0].Validity {
		return fmt.Errorf("文件夹已变更，请刷新")
	}
	b.Items = append([]mc.Summary(nil), b.Items...)
	for _, s := range items {
		if b.find(b.key(s)) < 0 {
			b.Items = append(b.Items, s)
		}
	}
	return nil
}

func (a *app) sync(more bool) {
	b := *a.box.Peek()
	if b.Account.ID == "" || a.locked.Peek() {
		return
	}
	a.stopPrefetch()
	a.runProgress("同步", false, func(ctx context.Context, post func(func())) (func(), error) {
		a.queueMu.Lock()
		defer a.queueMu.Unlock()
		if !more {
			b.Items = nil
		}
		offset := len(b.Items)
		if a.disk != nil {
			if err := a.disk.ReapplyQueue(ctx, b.Account); err != nil {
				return nil, fmt.Errorf("本地待同步状态恢复失败 · %w", err)
			}
			page, err := a.disk.Load(ctx, b.Account, b.Folder, offset, 100)
			if err == nil && (!more || len(page.Items) > 0) {
				local := b
				if len(local.Folders) == 0 {
					local.Folders = page.Folders
				}
				local.More = page.More
				if local.appendPage(page.Items) == nil {
					post(func() { a.publish(&local); a.status.Set("已加载本地邮件，正在同步…") })
				}
			}
		}
		flushed := a.flushQueueLocked(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if flushed.err != nil && (flushed.accountID == "" || flushed.accountID == b.Account.ID) {
			return nil, fmt.Errorf("待同步操作未完成 · %w", flushed.err)
		}
		if !more {
			fs, err := a.client.Folders(ctx, b.Account)
			if err != nil {
				return nil, fmt.Errorf("无法刷新文件夹 · %w", err)
			}
			b.Folders = fs
			post(func() {
				current := *a.box.Peek()
				if !slices.Equal(current.Folders, fs) {
					current.Folders = fs
					a.publish(&current)
				}
			})
		}
		reload := func() error {
			if a.disk == nil {
				return nil
			}
			page, err := a.disk.Load(ctx, b.Account, b.Folder, 0, max(100, len(b.Items)))
			if err != nil {
				return err
			}
			b.Items = page.Items
			b.More = page.More
			return nil
		}
		if !more && a.disk != nil {
			if state, ok, stateErr := a.disk.State(ctx, b.Account, b.Folder); stateErr == nil && ok {
				changes, syncErr := a.client.Sync(ctx, b.Account, b.Folder, state, 100)
				if syncErr != nil {
					return nil, syncErr
				}
				if !changes.Full {
					// Apply the UID and flag delta, then show the refreshed
					// top page from the cache. Any cache failure falls back
					// to the full page refresh below.
					cacheErr := a.disk.ApplySync(ctx, b.Account, b.Folder, changes)
					if cacheErr == nil {
						cacheErr = a.disk.SaveFolders(ctx, b.Account, b.Folders)
					}
					if cacheErr == nil {
						cacheErr = a.disk.ReapplyQueue(ctx, b.Account)
					}
					if cacheErr == nil {
						if loadErr := reload(); loadErr == nil {
							return func() {
								a.publish(&b)
								a.prefetch(b)
							}, nil
						} else {
							cacheErr = loadErr
						}
					}
				}
			}
		}
		items, err := a.client.List(ctx, b.Account, b.Folder, uint32(offset), 100)
		if err != nil {
			return nil, err
		}
		b.More = len(items) == 100
		if err = b.appendPage(items); err != nil {
			return nil, err
		}
		var cacheErr error
		if a.disk != nil {
			cacheErr = a.disk.StorePage(ctx, b.Account, b.Folder, mailcache.Page{Folders: b.Folders, Items: items, More: b.More}, !more)
			if cacheErr == nil {
				cacheErr = a.disk.ReapplyQueue(ctx, b.Account)
			}
			if cacheErr == nil {
				cacheErr = reload()
			}
		}
		return func() {
			a.publish(&b)
			if cacheErr != nil {
				a.status.Set("同步完成，本地缓存写入失败 · " + cacheErr.Error())
			} else {
				a.prefetch(b)
			}
		}, nil
	})
}

func (a *app) read(k key) {
	if a.locked.Peek() {
		return
	}
	a.applyCacheLimits()
	a.message.Set(nil)
	b := *a.box.Peek()
	s, ok := a.locate(k)
	if !ok {
		return
	}
	a.runProgress("读取邮件", false, func(ctx context.Context, post func(func())) (func(), error) {
		show := func(m mc.Message, status string, snapshot queueSnapshot, queued bool) func() {
			return func() {
				m.Summary.Preview = mc.PreviewText(m.Body)
				m.Summary.HasAttachments = len(m.Attachments) > 0
				if queued {
					a.applyQueueSnapshot(snapshot)
					a.kickQueue()
				}
				if a.chosen.Peek() != k {
					return
				}
				next := *a.box.Peek()
				if at := next.find(k); at >= 0 {
					next.Items = append([]mc.Summary(nil), next.Items...)
					if !next.Items[at].Seen && m.Summary.Seen {
						next.adjustUnread(next.Folder, -1)
					}
					next.Items[at] = m.Summary
					a.publish(&next)
				}
				a.searchReplace(k, m.Summary)
				a.updatePicked(k, func(p *mc.Summary) { *p = m.Summary })
				a.message.Set(&m)
				if status != "" {
					a.status.Set(status)
				}
			}
		}
		if a.disk != nil {
			if m, err := a.disk.Message(ctx, b.Account, b.Folder, s); err == nil {
				status := "已从本地读取"
				var snapshot queueSnapshot
				queued := false
				if !s.Seen {
					if _, err = a.disk.EnqueueOperation(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
						status = "已从本地读取，已读状态保存失败 · " + err.Error()
					} else {
						m.Summary.Seen = true
						snapshot, _ = a.snapshotQueue(ctx)
						queued = true
					}
				}
				return show(m, status, snapshot, queued), nil
			}
		}
		m, err := a.client.Read(ctx, b.Account, b.Folder, s)
		if err != nil {
			if s.Cached {
				post(func() {
					next := *a.box.Peek()
					if at := next.find(k); at >= 0 {
						next.Items = append([]mc.Summary(nil), next.Items...)
						next.Items[at].Cached = false
						a.publish(&next)
					}
					a.searchSetCached(k, false)
				})
			}
			return nil, fmt.Errorf("本地无可用正文 · %w", err)
		}
		status := ""
		var snapshot queueSnapshot
		queued := false
		if a.disk != nil {
			if err = a.disk.PutBody(ctx, b.Account, b.Folder, s, m.Raw); err == nil {
				m.Summary.Cached = true
				if !s.Seen {
					if _, err = a.disk.EnqueueOperation(ctx, b.Account, b.Folder, s, mailcache.ActionSeen, "true"); err != nil {
						status = "邮件已打开，已读状态保存失败 · " + err.Error()
					} else {
						m.Summary.Seen = true
						snapshot, _ = a.snapshotQueue(ctx)
						queued = true
					}
				}
			} else {
				status = "邮件已打开，本地缓存失败 · " + err.Error()
				if !s.Seen {
					status += "；已读状态未同步"
				}
			}
		} else {
			if !s.Seen {
				status = "邮件已打开，本地缓存不可用，已读状态未同步"
			}
		}
		m.Raw = nil
		return show(m, status, snapshot, queued), nil
	})
}

func (b *mailbox) adjustUnread(folder string, delta int) {
	for i, f := range b.Folders {
		if f.Name != folder || !f.CountKnown {
			continue
		}
		b.Folders = slices.Clone(b.Folders)
		b.Folders[i].Unseen = uint32(max(0, int(f.Unseen)+delta))
		return
	}
}

// Read just the sidebar before creating the window. Message pages still
// load in the background.
func (a *app) restoreFolders() {
	b := *a.box.Peek()
	if b.Account.ID == "" {
		return
	}
	for _, ac := range a.config.Peek().Accounts {
		if folders, err := a.disk.Folders(context.Background(), ac); err == nil {
			a.directories[ac.ID] = folders
		}
	}
	b.Folders = a.directories[b.Account.ID]
	a.box.Set(&b)
}

func (a *app) start() {
	a.loadQueueState()
	a.view()
	c := ui.Current()
	id := a.serial
	c.Post(func() {
		if a.serial == id {
			a.sync(false)
		}
		a.kickQueue()
		a.restoreDrafts(c)
	})
	var tick func()
	var cancel func()
	tick = func() {
		b := a.box.Peek()
		// Do not replace older pages or interrupt a read, draft or retry.
		if a.cancel == nil && a.mode.Peek() == "" && a.query.Peek() == "" && len(b.Items) <= 100 && a.pending.Peek() == nil && a.chosen.Peek().UID == 0 {
			a.sync(false)
		}
		cancel = c.After(3*time.Minute, tick)
	}
	cancel = c.After(3*time.Minute, tick)
	ui.OnCleanup(func() { cancel() })
}

func main() {
	st, err := mc.DefaultStore()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := st.Load()
	if err != nil {
		log.Fatal(err)
	}
	a := newApp(st, cfg)
	a.loadLayout()
	mygo.Theme.SetSource(themeSource(a.appearance.Peek()))
	dir, cacheErr := mailcache.DefaultDir()
	if cacheErr == nil {
		a.disk, cacheErr = mailcache.OpenCurrent(dir)
	}
	if cacheErr != nil {
		a.diskFailure = true
		log.Printf("mail cache unavailable: %v", cacheErr)
	} else {
		defer a.disk.Close()
		a.applyCacheLimits()
		if trimErr := a.disk.Trim(context.Background()); trimErr != nil {
			log.Printf("trim mail cache: %v", trimErr)
		}
		a.restoreFolders()
		pending, e := a.disk.PendingSent(context.Background(), cfg)
		if e != nil {
			log.Printf("load pending sent copies: %v", e)
			a.diskFailure = true
		}
		for _, p := range pending {
			a.pending.Set(&copyJob{id: p.ID, account: p.Account, identity: p.Identity, next: a.pending.Peek()})
		}
	}
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title: "Mailvell", Frameless: true, StateKey: "mail",
			Width: 1280, Height: 820, MinWidth: 1080, MinHeight: 700,
			Content: ui.View(a.start),
		})
		w.OnClose(func(e *mygo.CloseEvent) { a.mainClosing(w, e) })
		hideWindowBorder(w.NativeHandle())
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	a.stopQueue()
	a.stopDrafts()
	if err := a.saveLayout(); err != nil {
		log.Print("window layout could not be saved")
	}
}
