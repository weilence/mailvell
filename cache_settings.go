package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// cachePanel is the UI state of one account's cache controls. It lives on the
// app so rebuilding the settings page keeps pending saves and displayed usage.
type cachePanel struct {
	offline *ui.Signal[string]
	limit   *ui.Signal[string]
	usage   *ui.Signal[cacheUsage]
	note    *ui.Signal[string]
}

type cacheUsage struct {
	used    int64
	checked bool
	err     string
}

func offlineKey(days int) string {
	if days <= 0 {
		return "off"
	}
	return strconv.Itoa(days)
}

func parseOfflineKey(v string) (int, bool) {
	if v == "off" {
		return 0, true
	}
	days, err := strconv.Atoi(v)
	if err != nil || days <= 0 || !mc.ValidOfflineDays(days) {
		return 0, false
	}
	return days, true
}

func offlineLabel(v string) string {
	if v == "off" {
		return "关闭"
	}
	return v + " 天"
}

func offlineKeys() []string {
	options := mc.OfflineOptions()
	out := make([]string, len(options))
	for i, days := range options {
		out[i] = offlineKey(days)
	}
	return out
}

func limitKey(limit int64) string { return strconv.FormatInt(limit, 10) }

func parseLimitKey(v string) (int64, bool) {
	limit, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !mc.ValidCacheLimit(limit) {
		return 0, false
	}
	return limit, true
}

func limitKeys() []string {
	options := mc.CacheLimitOptions()
	out := make([]string, len(options))
	for i, limit := range options {
		out[i] = limitKey(limit)
	}
	return out
}

func limitLabel(v string) string {
	limit, err := strconv.ParseInt(v, 10, 64)
	if err != nil || limit <= 0 {
		limit = mc.DefaultCacheLimit
	}
	switch {
	case limit%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", limit>>30)
	case limit%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", limit>>20)
	}
	return formatCacheSize(limit)
}

func formatCacheSize(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1<<30:
		return trimDecimal(fmt.Sprintf("%.2f", float64(n)/(1<<30))) + " GiB"
	case n >= 1<<20:
		return trimDecimal(fmt.Sprintf("%.1f", float64(n)/(1<<20))) + " MiB"
	case n >= 1<<10:
		return trimDecimal(fmt.Sprintf("%.1f", float64(n)/(1<<10))) + " KiB"
	}
	return fmt.Sprintf("%d B", n)
}

func trimDecimal(v string) string {
	v = strings.TrimRight(v, "0")
	return strings.TrimRight(v, ".")
}

// cacheLimits maps each configured account's cache scope to its effective
// per-account body budget.
func cacheLimits(cfg mc.Config) map[string]int64 {
	limits := make(map[string]int64, len(cfg.Accounts))
	for _, ac := range cfg.Accounts {
		limits[mailcache.Scope(ac)] = ac.CacheLimitBytes()
	}
	return limits
}

// applyCacheLimits publishes the effective per-account budgets to the open
// cache. It only changes memory, so it is safe on the UI thread; Trim does the
// database and file work in the background.
func (a *app) applyCacheLimits() {
	if a.disk == nil {
		return
	}
	a.disk.SetCacheLimits(cacheLimits(*a.config.Peek()))
}

func (a *app) cachePanelFor(ac mc.Account) *cachePanel {
	if p := a.cachePanels[ac.ID]; p != nil {
		return p
	}
	p := &cachePanel{
		offline: ui.NewSignal(offlineKey(ac.OfflineWindow())),
		limit:   ui.NewSignal(limitKey(ac.CacheLimitBytes())),
		usage:   ui.NewSignal(cacheUsage{}),
		note:    ui.NewSignal(""),
	}
	if a.cachePanels == nil {
		a.cachePanels = map[string]*cachePanel{}
	}
	a.cachePanels[ac.ID] = p
	return p
}

func (a *app) cacheUsageText(ac mc.Account, p *cachePanel) string {
	limit := ac.CacheLimitBytes()
	if v, ok := parseLimitKey(p.limit.Get()); ok {
		limit = v
	}
	u := p.usage.Get()
	switch {
	case u.err != "":
		return "用量不可读 · " + u.err + " · 上限 " + limitLabel(limitKey(limit))
	case !u.checked:
		return "正在读取缓存用量…"
	}
	return "已缓存正文 " + formatCacheSize(u.used) + " / 上限 " + limitLabel(limitKey(limit))
}

func (a *app) cacheSettings() {
	ui.Text("存储与缓存").Style(a.heading())
	ui.Text("每个邮箱单独设置自动离线范围和正文缓存上限，修改后立即保存。关闭自动离线后不会在后台预取正文，打开邮件时仍会按需缓存。").Style(a.muted(), wide)
	if a.disk == nil {
		ui.Text("本地缓存不可用：用量不可读，正文不会缓存；下方设置仍可保存。").Style(s.TextColor(s.Palette.Danger), wide)
	}
	ui.Divider()
	accounts := a.config.Get().Accounts
	if len(accounts) == 0 {
		ui.Text("还没有邮箱账户").Style(a.muted())
		ui.Text("添加邮箱后，可以在这里分别设置每个账户的自动离线范围和正文缓存上限。").Style(a.muted(), wide)
		return
	}
	ui.ScrollView().Style(wide, grow).Children(func() {
		ui.Column().Style(wide, s.Gap(12)).Children(func() {
			for _, ac := range accounts {
				a.cacheSettingsAccount(ac)
			}
		})
	})
	ui.Text("缓存按账户分别计量；超过上限时回收该账户最久未打开的正文，摘要、正文预览、附件标记和搜索文本仍然保留。同一正文被多个账户引用时，每个账户各计一次，回收只解除当前账户的引用。").Style(a.muted(), wide)
}

func (a *app) cacheSettingsAccount(ac mc.Account) {
	p := a.cachePanelFor(ac)
	ui.Column().Style(wide, s.Padding(14), s.Gap(10), s.Radius(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Column().Style(wide, s.Gap(2)).Children(func() {
			ui.Text(accountName(ac)).Style(s.FontWeight(s.Bold), wide, s.MaxLines(1)).Tooltip(ac.Email)
			ui.Text(ac.Email).Style(a.muted(), wide, s.MaxLines(1)).Selectable()
		})
		ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text("自动离线范围").Style(a.muted(), s.Width(120))
			ui.SelectNamed(p.offline, offlineKeys(), offlineLabel).Label("自动离线范围 · " + accountName(ac)).Style(grow).Disabled(a.locked)
		})
		ui.Row().Style(wide, s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text("正文缓存上限").Style(a.muted(), s.Width(120))
			ui.SelectNamed(p.limit, limitKeys(), limitLabel).Label("正文缓存上限 · " + accountName(ac)).Style(grow).Disabled(a.locked)
		})
		ui.Text(func() string { return a.cacheUsageText(ac, p) }).Style(a.muted(), wide).Selectable()
		ui.Show(func() bool { return p.note.Get() != "" }, func() {
			ui.Text(p.note).Style(a.muted(), wide).Selectable()
		})
	})
	ui.Watch(p.offline.Get, func(string, string) { a.queueCacheSave(ac.ID) })
	ui.Watch(p.limit.Get, func(string, string) { a.queueCacheSave(ac.ID) })
}

// refreshCacheUsage reads every configured account's usage in the background.
// Only the latest request commits; results for removed accounts are dropped.
func (a *app) refreshCacheUsage() {
	window := ui.Current()
	a.cancelCacheUsageReads()
	serial := a.cacheUsageSerial
	cfg := *a.config.Peek()
	disk := a.disk
	for _, ac := range cfg.Accounts {
		a.cachePanelFor(ac)
	}
	if disk == nil {
		window.Post(func() {
			if a.cacheUsageSerial != serial {
				return
			}
			latest := a.config.Peek()
			for _, ac := range cfg.Accounts {
				if _, ok := accountByID(latest.Accounts, ac.ID); !ok {
					continue
				}
				if p := a.cachePanels[ac.ID]; p != nil {
					p.usage.Set(cacheUsage{err: "本地缓存不可用"})
				}
			}
		})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	a.cacheUsageCancel = cancel
	accounts := append([]mc.Account(nil), cfg.Accounts...)
	go func() {
		defer cancel()
		readings := make(map[string]cacheUsage, len(accounts))
		for _, ac := range accounts {
			used, err := disk.Usage(ctx, ac)
			if err != nil {
				readings[ac.ID] = cacheUsage{err: err.Error()}
			} else {
				readings[ac.ID] = cacheUsage{used: used, checked: true}
			}
		}
		window.Post(func() {
			if a.cacheUsageSerial != serial {
				return
			}
			a.cacheUsageCancel = nil
			latest := a.config.Peek()
			for id, reading := range readings {
				if _, ok := accountByID(latest.Accounts, id); !ok {
					continue
				}
				if p := a.cachePanels[id]; p != nil {
					p.usage.Set(reading)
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

// queueCacheSave records the account's current choices and starts saving when
// no other save is running. The queue is touched on the UI thread only.
func (a *app) queueCacheSave(accountID string) {
	p := a.cachePanels[accountID]
	ac, ok := accountByID(a.config.Peek().Accounts, accountID)
	if p == nil || !ok {
		return
	}
	days, okDays := parseOfflineKey(p.offline.Peek())
	limit, okLimit := parseLimitKey(p.limit.Peek())
	if !okDays || !okLimit || (days == ac.OfflineWindow() && limit == ac.CacheLimitBytes()) {
		return
	}
	if !slices.Contains(a.cacheQueue, accountID) {
		a.cacheQueue = append(a.cacheQueue, accountID)
	}
	p.note.Set("正在保存…")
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
	p := a.cachePanels[id]
	cfg := *a.config.Peek()
	ac, ok := accountByID(cfg.Accounts, id)
	if p == nil || !ok {
		a.runNextCacheSave()
		return
	}
	days, okDays := parseOfflineKey(p.offline.Peek())
	limit, okLimit := parseLimitKey(p.limit.Peek())
	if !okDays || !okLimit || (days == ac.OfflineWindow() && limit == ac.CacheLimitBytes()) {
		if p.note.Peek() == "正在保存…" {
			p.note.Set("")
		}
		a.runNextCacheSave()
		return
	}
	item := ac
	item.OfflineDays = &days
	item.CacheLimit = limit
	a.cacheSaving = true
	window := ui.Current()
	disk := a.disk
	prevDays := ac.OfflineWindow()
	var boxAccount mc.Account
	var boxFolder string
	boxItems := 0
	if cur := a.box.Peek(); cur != nil && cur.Account.ID != "" {
		boxAccount, boxFolder, boxItems = cur.Account, cur.Folder, len(cur.Items)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		next, err := a.store.PutAccount(cfg, item, "", "")
		var trimErr, usageErr, pageErr error
		var used int64
		var page mailcache.Page
		if err == nil && disk != nil {
			disk.SetCacheLimits(cacheLimits(next))
			if trimErr = disk.Trim(ctx); trimErr == nil {
				used, usageErr = disk.Usage(ctx, item)
				if boxFolder != "" {
					page, pageErr = disk.Load(ctx, boxAccount, boxFolder, 0, max(100, boxItems))
				}
			}
		}
		window.Post(func() {
			a.cacheSaving = false
			curDays, okCurDays := parseOfflineKey(p.offline.Peek())
			curLimit, okCurLimit := parseLimitKey(p.limit.Peek())
			current := a.cachePanels[id] == p && okCurDays && okCurLimit
			if err != nil {
				// Roll back only when the user has not chosen something else
				// while this save was running.
				if current && curDays == days && curLimit == limit {
					p.offline.Set(offlineKey(ac.OfflineWindow()))
					p.limit.Set(limitKey(ac.CacheLimitBytes()))
					p.note.Set("保存失败 · " + err.Error())
				} else if current && !slices.Contains(a.cacheQueue, id) {
					a.cacheQueue = append(a.cacheQueue, id)
				}
				a.runNextCacheSave()
				return
			}
			a.updateConfig(next)
			a.refreshCachedAccount(item)
			if cur := a.box.Peek(); cur != nil && cur.Account.ID == id && prevDays != item.OfflineWindow() {
				a.stopPrefetch()
			}
			newer := !current || curDays != days || curLimit != limit
			a.cancelCacheUsageReads()
			switch {
			case disk == nil:
				p.usage.Set(cacheUsage{err: "本地缓存不可用"})
			case trimErr != nil:
				// Keep the previous reading; the refresh below reports the error.
			case usageErr != nil:
				p.usage.Set(cacheUsage{err: usageErr.Error()})
			default:
				p.usage.Set(cacheUsage{used: used, checked: true})
			}
			if pageErr == nil && boxFolder != "" {
				a.mergeCachedFlags(boxAccount, boxFolder, page)
			}
			switch {
			case newer:
				if !slices.Contains(a.cacheQueue, id) {
					a.cacheQueue = append(a.cacheQueue, id)
				}
				p.note.Set("正在保存…")
			case trimErr != nil:
				p.note.Set("已保存，但清理缓存失败 · " + trimErr.Error())
			case usageErr != nil:
				p.note.Set("已保存，但用量读取失败 · " + usageErr.Error())
			case disk == nil:
				p.note.Set("已保存；本地缓存不可用，未清理正文")
			default:
				p.note.Set("已保存")
			}
			if disk == nil || trimErr != nil {
				a.refreshCacheUsage()
			}
			a.runNextCacheSave()
		})
	}()
}

// refreshCachedAccount updates the in-memory mailbox snapshots of an account
// whose non-routing settings changed, so running prefetch batches and later
// navigations see the new cache window without discarding loaded pages.
func (a *app) refreshCachedAccount(ac mc.Account) {
	same := func(old mc.Account) bool {
		return old.ID == ac.ID && old.Email == ac.Email && old.Incoming == ac.Incoming && old.Outgoing == ac.Outgoing
	}
	if cur := a.box.Peek(); cur != nil && same(cur.Account) {
		next := *cur
		next.Account = ac
		a.box.Set(&next)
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
func (a *app) mergeCachedFlags(account mc.Account, folder string, page mailcache.Page) {
	cur := a.box.Peek()
	if cur == nil || cur.Account.ID != account.ID || cur.Folder != folder || mailcache.Scope(cur.Account) != mailcache.Scope(account) {
		return
	}
	cached := make(map[key]mc.Summary, len(page.Items))
	for _, s := range page.Items {
		cached[cur.key(s)] = s
	}
	next := *cur
	next.Items = append([]mc.Summary(nil), cur.Items...)
	changed := false
	for j := range next.Items {
		if s, ok := cached[next.key(next.Items[j])]; ok {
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
