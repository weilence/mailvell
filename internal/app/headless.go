package app

import (
	"crypto/x509"
	"slices"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

// Headless tests use the real conversation controller without a browser surface.
func newApp(st mc.Store, c mc.Config) *app { return newApplication(st, c, nil) }

// HeadlessOptions supplies the main view's dependencies without opening a
// native window. The caller owns Cache and must keep it open until Close.
type HeadlessOptions struct {
	Store       mc.Store
	Config      mc.Config
	Cache       *storage.Cache
	Roots       *x509.CertPool
	Policy      *mailsync.Policy
	DisableSync bool
}

type Headless struct{ a *app }

func (h *Headless) ReaderCards() []view.HeadlessCard { return h.a.views.HeadlessCards() }

func NewHeadless(o HeadlessOptions) *Headless {
	a := newApp(o.Store, o.Config)
	a.client.Roots = o.Roots
	a.disk = o.Cache
	if o.DisableSync {
		a.stopSync()
		a.syncs = nil
	} else if o.Policy != nil {
		a.syncs.SetPolicyOverride(o.Policy)
	}
	if a.disk != nil {
		a.client.IDs = a.disk
		a.restoreFolders()
	}
	a.prepareMainView()
	return &Headless{a}
}

// Start is the same root callback used by the desktop main window.
func (h *Headless) Start() { h.a.start() }

func (h *Headless) Close() {
	a := h.a
	a.stop()
	a.stopSearch()
	a.cancelCacheUsageReads()
	a.stopPrefetch()
	a.stopSync()
	a.stopQueue()
	a.stopDrafts()
	a.warmReads.Wait()
	a.imageWrites.Wait()
}

// UpdateConfig applies a committed configuration on the UI thread.
func (h *Headless) UpdateConfig(next mc.Config) { h.a.updateConfig(next) }

// MainSnapshot observes a frame without exposing writable UI signals.
type MainSnapshot struct {
	Box                       view.Mailbox
	Chosen                    view.Key
	Status, MessageBody       string
	Locked, SyncFailed        bool
	QueuePending, QueueFailed int
}

func (h *Headless) Snapshot() MainSnapshot {
	a := h.a
	b := *a.Box.Peek()
	b.Items = slices.Clone(b.Items)
	b.Folders = slices.Clone(b.Folders)
	var body string
	if m := a.Message.Peek(); m != nil {
		body = m.Body
	}
	return MainSnapshot{
		MessageBody: body,
		Box:         b, Chosen: a.Chosen.Peek(), Status: a.Status.Peek(),
		Locked: a.Locked.Peek(), SyncFailed: a.SyncFailed.Peek(),
		QueuePending: a.QueuePending.Peek(), QueueFailed: a.QueueFailed.Peek(),
	}
}

func (h *Headless) CachedItems(accountID, folder string) []mail.Summary {
	if b := h.a.cache[[2]string{accountID, folder}]; b != nil {
		return slices.Clone(b.Items)
	}
	return nil
}
