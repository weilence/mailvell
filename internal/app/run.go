package app

import (
	"context"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

// Run is the desktop process entrypoint used by the root main package. It
// composes configuration, local cache, native windows, background services and
// orderly shutdown without exposing application state to lower packages.
func Run() {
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
	mygo.Theme.SetSource(view.ThemeSource(a.Appearance.Peek()))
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
		if e := a.outbox.RestorePending(context.Background()); e != nil {
			log.Printf("load pending sent copies: %v", e)
			a.diskFailure = true
		}
		a.syncArchivePending()
	}
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title: "Mailvell", Frameless: true, StateKey: "mail",
			Width: 1280, Height: 820, MinWidth: 1080, MinHeight: 700,
			Content: ui.View(a.view),
		})
		w.OnClose(func(e *mygo.CloseEvent) { a.mainClosing(w, e) })
		view.HideWindowBorder(w.NativeHandle())
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	a.stopSync()
	a.stopQueue()
	a.stopDrafts()
	if err := a.saveLayout(); err != nil {
		log.Print("window layout could not be saved")
	}
}
