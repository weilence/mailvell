package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/delivery"
	"github.com/weilence/mailvell/internal/mail/drafts"
	"github.com/weilence/mailvell/internal/mail/html"
	"github.com/weilence/mailvell/internal/mail/operations"
	"github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

type app struct {
	*view.State
	switchMode bool
	sessions   *sessionStore
	resumeKey  key

	directories      map[string][]mail.Folder
	disk             *storage.Cache
	diskFailure      bool
	imageWrites      sync.WaitGroup
	warmCancel       context.CancelFunc
	warmReads        sync.WaitGroup
	copySerial       int
	store            mc.Store
	client           mc.Client
	searchSerial     int
	searchCancel     context.CancelFunc
	searchCache      func(context.Context, account.Account, string, string, int) (storage.SearchResult, error)
	cancel           context.CancelFunc
	serial           int
	cache            map[[2]string]*mailbox
	folderRevision   map[[2]string]uint64
	syncs            *mailsync.Coordinator
	refreshSerial    uint64
	cacheQueue       []string
	cacheSaving      bool
	cacheUsageSerial int
	cacheUsageCancel context.CancelFunc
	applyTheme       func(string)
	deliverMail      func(context.Context, account.Account, account.Identity, mail.Draft) (string, []byte, error, error)
	openComposer     func(*composer)
	openBrowser      func(string) error
	composers        []*composer
	switchingAccount string
	draftService     *drafts.Service
	draftsLoaded     bool
	saveDraft        func(context.Context, storage.Draft) (storage.Draft, error)
	deleteDraft      func(context.Context, string) error
	operations       *operations.Service
	delivery         *delivery.Service
	views            *view.View
	newWindow        func(windowSpec) nativeWindow
	mainWin          nativeWindow
	settings         *settingsWindow
	accounts         *accountsWindow
}

func newApplication(st mc.Store, c mc.Config, reader view.ReaderFactory) *app {
	b := &view.Mailbox{Folder: "INBOX"}
	if len(c.Accounts) > 0 {
		b.Account = c.Accounts[0]
	}
	a := &app{
		State:          view.NewState(&c, b),
		directories:    make(map[string][]mail.Folder),
		store:          st,
		client:         mc.Client{IDs: &storage.TransientIDs{}, Secrets: st.Secrets, OAuth: oauth.New(st.Secrets)},
		cache:          map[[2]string]*mailbox{},
		folderRevision: map[[2]string]uint64{},
	}
	a.applyTheme = func(v string) {
		if mygo.App.IsReady() {
			mygo.Theme.SetSource(view.ThemeSource(v))
		}
	}
	a.saveDraft = func(ctx context.Context, d storage.Draft) (storage.Draft, error) {
		if a.disk == nil {
			return storage.Draft{}, errors.New("本地缓存不可用")
		}
		return a.disk.SaveDraft(ctx, d)
	}
	a.deleteDraft = func(ctx context.Context, id string) error {
		if a.disk == nil {
			return errors.New("本地缓存不可用")
		}
		return a.disk.DeleteDraft(ctx, id)
	}
	a.deliverMail = a.deliverMessage
	a.openComposer = a.showComposeWindow
	a.openBrowser = mygo.Shell.OpenExternal
	a.draftService = drafts.NewService(drafts.Backend{
		Save: func(ctx context.Context, d storage.Draft) (storage.Draft, error) {
			return a.saveDraft(ctx, d)
		},
		Delete: func(ctx context.Context, id string) error {
			return a.deleteDraft(ctx, id)
		},
		Load: func(ctx context.Context, after string) ([]storage.Draft, error) {
			if a.disk == nil {
				return nil, errors.New("本地缓存不可用")
			}
			return a.disk.Drafts(ctx, after)
		},
	}, a.draftDebounce)
	a.delivery = delivery.New(func() *storage.Cache { return a.disk }, func() mc.Client { return a.client })
	a.operations = operations.New(operations.Options{
		Cache:  func() *storage.Cache { return a.disk },
		Client: func() mc.Client { return a.client },
		Config: c,
		Events: a.postQueueState,
	})
	a.newWindow = a.createNativeWindow
	a.syncs = mailsync.New(mailsync.Options{
		Cache:  func() *storage.Cache { return a.disk },
		Client: func() mc.Client { return a.client },
		Config: c,
		Queue:  a.operations,
		Events: a.handleSyncEvent,
	})
	actions := a.actions()
	actions.NewReaderView = reader
	a.views = view.NewView(a.State, actions)
	return a
}

func (a *app) actions() view.Actions {
	return view.Actions{
		NewMessage:        a.newMessage,
		Sync:              a.sync,
		RetryQueue:        a.retryQueue,
		AbandonQueue:      a.abandonQueue,
		RetryArchive:      a.retryArchive,
		SaveAttachment:    a.saveFile,
		SaveAttachments:   a.saveFiles,
		SaveAttachmentZIP: a.saveAttachmentZIP,
		OpenLocalDraft:    a.openLocalDraft,
		CopyMIME:          a.copyMIME,
		SetImageSender:    a.setImageSender,
		SetTrackerSource:  a.setTrackerSource,
		ImageStore: func() mailhtml.ImageStore {
			if a.disk == nil {
				return nil
			}
			return a.disk
		},
		ClearRemoteImages: a.clearRemoteImages,
		SaveImageMode:     a.saveImageMode,
		GrantImages:       a.grantImages,
		SaveImageProxy:    a.saveImageProxy,
		OpenFolder:        a.open,
		OpenSettings:      a.openSettings,
		OpenAccounts:      a.openAccounts,
		AddAccount:        a.newAccount,
		CloseSettings:     a.closeSettings,
		CloseAccounts:     a.closeAccounts,
		DiscardAccounts:   a.discardAccounts,
		SearchChanged:     a.searchChanged,
		SearchRemote:      a.searchRemote,
		SelectionChanged:  a.selectionChanged,
		Read:              a.read,
		LoadThread:        a.loadThread,
		ThreadSeen:        a.threadSeen,
		LoadCachedThread:  a.loadCachedThread,
		MarkMany:          a.markMany,
		SetSeen: func(k key, seen bool) {
			a.setSeen(k, seen)
		},
		SetLabel:      a.setLabel,
		Move:          a.move,
		Respond:       a.respondToMessage,
		RespondInline: a.respondInline,
		Folders: func(accountID string) []mail.Folder {
			return a.directories[accountID]
		},
		CancelAuthorization: a.cancelAuthorization,
		DeleteAccount:       a.deleteAccount,
		DiscoverAccounts:    a.discoverAccounts,
		RestoreAccounts:     a.restoreAccounts,
		TransferAccounts:    a.transferAccounts,
		SaveAccount:         a.saveAccount,
		SaveIdentity:        a.saveIdentity,
		CacheAvailable: func() bool {
			return a.disk != nil
		},
		PlainStorage: a.store.Keys.IsPlain(),
		SetCLI: func(grant *mc.CLIGrant, enable bool) {
			store := a.store
			a.run("保存命令行访问权限", true, func(ctx context.Context) (func(), error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				next, err := store.PutCLI(grant, enable)
				if err != nil {
					return nil, err
				}
				return func() { a.updateConfig(next) }, nil
			})
		},
		SwitchEncryption:           a.restartForMigration,
		RefreshCacheUsage:          a.refreshCacheUsage,
		QueueCacheSave:             a.queueCacheSave,
		SaveSyncSettings:           a.saveSyncSettingsFromPanel,
		RestoreDefaultSyncSettings: a.restoreDefaultSyncSettings,
		ApplyTheme: func(v string) {
			if a.applyTheme != nil {
				a.applyTheme(v)
			}
		},
		Cleanups: []func(){
			a.stop, a.stopSync, a.stopPrefetch, a.stopQueue, a.stopSearch, a.cancelCacheUsageReads,
		},
	}
}

func (a *app) view() { a.views.Root() }

func (a *app) stop() {
	a.stopWarming()
	a.serial++
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

func (a *app) stopSync() {
	if a.syncs != nil {
		a.syncs.Stop()
	}
}

func (a *app) stopPrefetch() {
	if a.syncs != nil {
		a.syncs.StopPrefetch()
	}
}

func (a *app) stopQueue() {
	if a.operations != nil {
		a.operations.Stop()
	}
}

func (a *app) stopDrafts() {
	if a.draftService != nil {
		a.draftService.Stop(a.flushOpenDrafts)
	}
}

func (a *app) setStatus(kind statusKind, text string) {
	a.StatusKind.Set(kind)
	a.Status.Set(text)
}

// Browse requests supersede one another. Mutations hold the UI lock until
// their completion so navigation cannot hide a delivery or move result.
func (a *app) run(label string, lock bool, work func(context.Context) (func(), error)) {
	a.runProgress(statusPlain, label, lock, func(ctx context.Context, _ func(func())) (func(), error) { return work(ctx) })
}

func (a *app) runProgress(kind statusKind, label string, lock bool, work func(context.Context, func(func())) (func(), error)) {
	a.runProgressWithError(kind, label, lock, nil, work)
}

// runForm runs a dialog submission and reports the concrete failure to that
// dialog while keeping the main window's status consistent.
func (a *app) runForm(label string, failure *ui.Signal[string], work func(context.Context) (func(), error)) {
	a.runProgressWithError(statusPlain, label, true, failure, func(ctx context.Context, _ func(func())) (func(), error) {
		return work(ctx)
	})
}

func (a *app) runProgressWithError(kind statusKind, label string, lock bool, failure *ui.Signal[string], work func(context.Context, func(func())) (func(), error)) {
	if a.Locked.Peek() {
		return
	}
	a.stop()
	id := a.serial
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	a.cancel = cancel
	a.setStatus(kind, label+"…")
	a.Locked.Set(lock)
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
		a.postAcrossWindows(c, func() {
			if id != a.serial {
				return
			}
			a.cancel = nil
			a.switchingAccount = ""
			a.Authorizing.Set(false)
			a.Locked.Set(false)
			if err != nil {
				a.setStatus(statusPlain, label+"失败 · "+err.Error())
				if failure != nil {
					failure.Set(label + "失败 · " + err.Error())
				}
				return
			}
			a.setStatus(statusPlain, label+"完成")
			if apply != nil {
				apply()
			}
		})
	}()
}

// postAcrossWindows delivers one UI completion through the first window that
// is still alive to run it. A modal dialog can be torn down together with its
// owner while a background save is in flight; the outcome must still release
// the interaction lock and update configuration, and must run only once.
func (a *app) postAcrossWindows(primary *ui.Context, fn func()) {
	var once sync.Once
	run := func() { once.Do(fn) }
	seen := map[*ui.Context]bool{}
	post := func(c *ui.Context) {
		if c == nil || seen[c] {
			return
		}
		seen[c] = true
		c.Post(run)
	}
	post(primary)
	post(a.Win)
	for _, c := range a.composers {
		if c != nil {
			post(c.Context)
		}
	}
}

// Set the loading state before the first frame so the empty folder hint stays hidden.
func (a *app) prepareMainView() {
	a.LocalFolderLoading.Set(a.disk != nil && a.Box.Peek().Account.ID != "" && !a.Restoring.Peek())
}

func (a *app) start() {
	a.view()
	c := ui.Current()
	a.watchSession()
	a.suggestRecovery()
	id := a.serial
	restoring := a.Restoring.Peek()
	finish := func() {
		if a.serial == id || restoring {
			a.loadQueueState()
			if a.syncs != nil {
				a.syncs.StartAll()
			}
			b := *a.Box.Peek()
			if b.Account.ID != "" {
				if restoring {
					if a.syncs != nil {
						a.syncs.SetSelected(b.Account.ID, b.Folder)
					}
					a.requestFolderSync(b.Account, b.Folder, false)
				} else {
					a.openNow(b.Account, b.Folder)
				}
			}
		}
		a.kickQueue()
		a.restoreDrafts(c)
	}
	if restoring {
		a.restoreReading(c, finish)
	} else {
		c.Post(finish)
	}
}

func (a *app) draftDebounce() time.Duration {
	if a.Config == nil {
		return drafts.DefaultDebounce
	}
	cfg := a.Config.Peek()
	if cfg == nil {
		return drafts.DefaultDebounce
	}
	ms := cfg.EffectiveSync().DraftDebounceMilliseconds
	return time.Duration(ms) * time.Millisecond
}
