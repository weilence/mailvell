package app

import (
	"context"
	"time"

	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

// refreshCacheUsage reads every configured account's usage in the background.
// Only the latest request commits; results for removed accounts are dropped.
func (a *app) refreshCacheUsage() {
	window := a.Win
	post := func(fn func()) {
		if window != nil {
			window.Post(fn)
		} else {
			fn()
		}
	}
	a.cancelCacheUsageReads()
	serial := a.cacheUsageSerial
	cfg := *a.Config.Peek()
	disk := a.disk
	for _, ac := range cfg.Accounts {
		a.CachePanelFor(ac)
	}
	if disk == nil {
		post(func() {
			if a.cacheUsageSerial != serial {
				return
			}
			latest := a.Config.Peek()
			for _, ac := range cfg.Accounts {
				if _, ok := latest.AccountByID(ac.ID); !ok {
					continue
				}
				if p := a.CachePanels[ac.ID]; p != nil {
					p.Usage.Set(view.CacheUsage{Err: "本地缓存不可用"})
				}
			}
		})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	a.cacheUsageCancel = cancel
	accounts := append([]acct.Account(nil), cfg.Accounts...)
	go func() {
		defer cancel()
		readings := make(map[string]view.CacheUsage, len(accounts))
		for _, ac := range accounts {
			used, err := disk.Usage(ctx, ac)
			var images int64
			if err == nil {
				images, err = disk.RemoteImageUsage(ctx, ac)
			}
			if err != nil {
				readings[ac.ID] = view.CacheUsage{Err: err.Error()}
			} else {
				readings[ac.ID] = view.CacheUsage{Images: images, Used: used, Checked: true}
			}
		}
		post(func() {
			if a.cacheUsageSerial != serial {
				return
			}
			a.cacheUsageCancel = nil
			latest := a.Config.Peek()
			for id, reading := range readings {
				if _, ok := latest.AccountByID(id); !ok {
					continue
				}
				if p := a.CachePanels[id]; p != nil {
					p.Usage.Set(reading)
				}
			}
		})
	}()
}

func (a *app) cancelCacheUsageReads() {
	a.cacheUsageSerial++
	if a.cacheUsageCancel != nil {
		a.cacheUsageCancel()
		a.cacheUsageCancel = nil
	}
}

// refreshCachedAccount updates the in-memory mailbox snapshots of an account
// whose non-routing settings changed, so running prefetch batches and later
// navigations see the new cache window without discarding loaded pages.
func (a *app) refreshCachedAccount(ac acct.Account) {
	same := func(old acct.Account) bool {
		return old.ID == ac.ID && old.Email == ac.Email && old.Incoming == ac.Incoming && old.Outgoing == ac.Outgoing
	}
	if cur := a.Box.Peek(); cur != nil && same(cur.Account) {
		next := *cur
		next.Account = ac
		a.Box.Set(&next)
	}
	for k, m := range a.cache {
		if m != nil && same(m.Account) {
			next := *m
			next.Account = ac
			a.cache[k] = &next
		}
	}
}

// mergeCachedFlags applies the cached markers read after trimming to the
// currently displayed folder, leaving everything else in place.
func (a *app) mergeCachedFlags(account acct.Account, folder string, page storage.Page) {
	cur := a.Box.Peek()
	if cur == nil || cur.Account.ID != account.ID || cur.Folder != folder || storage.Scope(cur.Account) != storage.Scope(account) {
		return
	}
	cached := make(map[key]mail.Summary, len(page.Items))
	for _, s := range page.Items {
		cached[cur.Key(s)] = s
	}
	next := *cur
	next.Items = append([]mail.Summary(nil), cur.Items...)
	changed := false
	for j := range next.Items {
		if s, ok := cached[next.Key(next.Items[j])]; ok {
			if next.Items[j].Cached != s.Cached || next.Items[j].Preview != s.Preview || next.Items[j].HasAttachments != s.HasAttachments {
				next.Items[j].Cached = s.Cached
				next.Items[j].Preview = s.Preview
				next.Items[j].HasAttachments = s.HasAttachments
				changed = true
			}
		}
	}
	if changed {
		a.publish(&next)
	}
}

func (a *app) clearRemoteImages(id string) {
	ac, ok := a.Config.Peek().AccountByID(id)
	p, disk := a.CachePanels[id], a.disk
	if !ok || p == nil {
		return
	}
	if disk == nil {
		p.Note.Set("本地缓存不可用")
		return
	}
	a.runForm("清除图片缓存", p.Note, func(ctx context.Context) (func(), error) {
		if err := disk.ClearRemoteImages(ctx, ac); err != nil {
			return nil, err
		}
		return func() { a.refreshCacheUsage(); p.Note.Set("图片缓存已清除") }, nil
	})
}
