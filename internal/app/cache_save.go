package app

import (
	"context"
	"slices"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

// queueCacheSave records the account's current choices and starts saving when
// no other save is running. The queue is touched on the UI thread only.
func (a *app) queueCacheSave(accountID string) {
	p := a.CachePanels[accountID]
	ac, ok := a.Config.Peek().AccountByID(accountID)
	if p == nil || !ok {
		return
	}
	days, okDays := view.ParseOfflineKey(p.Offline.Peek())
	limit, okLimit := view.ParseLimitKey(p.Limit.Peek())
	if !okDays || !okLimit || (days == ac.OfflineWindow() && limit == ac.CacheLimitBytes()) {
		return
	}
	if !slices.Contains(a.cacheQueue, accountID) {
		a.cacheQueue = append(a.cacheQueue, accountID)
	}
	p.Note.Set("正在保存…")
	a.runNextCacheSave()
}

// runNextCacheSave saves one account's cache settings off the UI thread, then
// posts the outcome back. Saves run one at a time so a later change always
// starts from the configuration the earlier save wrote.
func (a *app) runNextCacheSave() {
	if a.cacheSaving || len(a.cacheQueue) == 0 {
		return
	}
	id := a.cacheQueue[0]
	a.cacheQueue = a.cacheQueue[1:]
	p := a.CachePanels[id]
	cfg := *a.Config.Peek()
	ac, ok := cfg.AccountByID(id)
	if p == nil || !ok {
		a.runNextCacheSave()
		return
	}
	days, okDays := view.ParseOfflineKey(p.Offline.Peek())
	limit, okLimit := view.ParseLimitKey(p.Limit.Peek())
	if !okDays || !okLimit || (days == ac.OfflineWindow() && limit == ac.CacheLimitBytes()) {
		if p.Note.Peek() == "正在保存…" {
			p.Note.Set("")
		}
		a.runNextCacheSave()
		return
	}
	item := ac
	item.OfflineDays = &days
	item.CacheLimit = limit
	a.cacheSaving = true
	window := a.Win
	post := func(fn func()) {
		if window != nil {
			window.Post(fn)
		} else {
			fn()
		}
	}
	disk := a.disk
	prevDays := ac.OfflineWindow()
	var boxAccount account.Account
	var boxFolder string
	if cur := a.Box.Peek(); cur != nil && cur.Account.ID != "" {
		boxAccount, boxFolder = cur.Account, cur.Folder
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		next, err := a.store.PutAccount(cfg, item, "", "")
		var trimErr, usageErr, pageErr error
		var used, images int64
		var page storage.Page
		if err == nil && disk != nil {
			disk.SetCacheLimits(cacheLimits(next))
			if trimErr = disk.Trim(ctx); trimErr == nil {
				used, usageErr = disk.Usage(ctx, item)
				if usageErr == nil {
					images, usageErr = disk.RemoteImageUsage(ctx, item)
				}
				if boxFolder != "" {
					page, pageErr = disk.LoadFolder(ctx, boxAccount, boxFolder)
				}
			}
		}
		post(func() {
			a.cacheSaving = false
			curDays, okCurDays := view.ParseOfflineKey(p.Offline.Peek())
			curLimit, okCurLimit := view.ParseLimitKey(p.Limit.Peek())
			current := a.CachePanels[id] == p && okCurDays && okCurLimit
			if err != nil {
				// Roll back only when the user has not chosen something else
				// while this save was running.
				if current && curDays == days && curLimit == limit {
					p.Offline.Set(view.OfflineKey(ac.OfflineWindow()))
					p.Limit.Set(view.LimitKey(ac.CacheLimitBytes()))
					p.Note.Set("保存失败 · " + err.Error())
				} else if current && !slices.Contains(a.cacheQueue, id) {
					a.cacheQueue = append(a.cacheQueue, id)
				}
				a.runNextCacheSave()
				return
			}
			a.updateConfig(next)
			a.refreshCachedAccount(item)
			if cur := a.Box.Peek(); cur != nil && cur.Account.ID == id && prevDays != item.OfflineWindow() {
				a.stopPrefetch()
			}
			newer := !current || curDays != days || curLimit != limit
			a.cancelCacheUsageReads()
			switch {
			case disk == nil:
				p.Usage.Set(view.CacheUsage{Err: "本地缓存不可用"})
			case trimErr != nil:
				// Keep the previous reading; the refresh below reports the error.
			case usageErr != nil:
				p.Usage.Set(view.CacheUsage{Err: usageErr.Error()})
			default:
				p.Usage.Set(view.CacheUsage{Images: images, Used: used, Checked: true})
			}
			if pageErr == nil && boxFolder != "" {
				a.mergeCachedFlags(boxAccount, boxFolder, page)
			}
			switch {
			case newer:
				if !slices.Contains(a.cacheQueue, id) {
					a.cacheQueue = append(a.cacheQueue, id)
				}
				p.Note.Set("正在保存…")
			case trimErr != nil:
				p.Note.Set("已保存，但清理缓存失败 · " + trimErr.Error())
			case usageErr != nil:
				p.Note.Set("已保存，但用量读取失败 · " + usageErr.Error())
			case disk == nil:
				p.Note.Set("已保存；本地缓存不可用，未清理正文")
			default:
				p.Note.Set("已保存")
			}
			if disk == nil || trimErr != nil {
				a.refreshCacheUsage()
			}
			a.runNextCacheSave()
		})
	}()
}
