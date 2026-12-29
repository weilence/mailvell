package app

import (
	"context"
	"log"

	"github.com/egoist/mygo"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailhtml"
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
	a := newApplication(st, cfg, mailhtml.NewView)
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
		a.client.IDs = a.disk
		defer a.disk.Close()
		defer a.imageWrites.Wait()
		defer a.warmReads.Wait()
		defer a.stopWarming()
		a.applyCacheLimits()
		if trimErr := a.disk.Trim(context.Background()); trimErr != nil {
			log.Printf("trim mail cache: %v", trimErr)
		}
		a.restoreFolders()
		if e := a.delivery.RestorePending(context.Background(), cfg); e != nil {
			log.Printf("load pending sent copies: %v", e)
			a.diskFailure = true
		}
		a.syncArchivePending()
	}
	a.prepareSession()
	defer a.sessions.close()
	mygo.App.WhenReady(func() {
		a.installMenu()
		a.openMainWindow()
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
