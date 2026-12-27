package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// searchView is the list shown while a query is active. box.Items stays
// untouched, so clearing the query restores the loaded page, selection and
// reader without reloading anything.
type searchView struct {
	query     string
	loading   bool
	items     []mc.Summary
	total     int
	cached    int
	truncated bool
	fallback  bool
	loaded    int
	problem   string
}

func (sv *searchView) clone() *searchView {
	cp := *sv
	cp.items = append([]mc.Summary(nil), sv.items...)
	return &cp
}

func matchesSummaryText(s mc.Summary, query string) bool {
	for _, field := range []string{s.Subject, s.From, s.To, s.Cc} {
		if strings.Contains(mailcache.NormalizeSearch(field), query) {
			return true
		}
	}
	return false
}

func filterLoaded(items []mc.Summary, query string) []mc.Summary {
	out := []mc.Summary{}
	for _, s := range items {
		if matchesSummaryText(s, query) {
			out = append(out, s)
		}
	}
	return out
}

func searchRows(b *mailbox, sv *searchView) []row {
	out := make([]row, 0, len(sv.items))
	for _, s := range sv.items {
		out = append(out, row{s, b.key(s), 0})
	}
	return out
}

// stopSearch cancels the running query and makes every posted result stale.
func (a *app) stopSearch() {
	a.searchSerial++
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
}

// clearSearch returns the list to the loaded page.
func (a *app) clearSearch() {
	a.stopSearch()
	if a.search.Peek() != nil {
		a.search.Set(nil)
	}
}

// searchChanged starts a new local query. Only the newest generation may
// publish; database work and cancellation stay off the UI thread.
func (a *app) searchChanged(raw string) {
	a.stopSearch()
	id := a.searchSerial
	query := mailcache.NormalizeSearch(raw)
	b := *a.box.Peek()
	if query == "" {
		if a.search.Peek() != nil {
			a.search.Set(nil)
		}
		return
	}
	if a.search.Peek() == nil && a.searchScroll != nil {
		a.searchScroll.ScrollTo(0, 0)
	}
	fallback := func(problem string) {
		items := filterLoaded(b.Items, query)
		a.search.Set(&searchView{query: query, items: items, total: len(items), cached: len(b.Items),
			fallback: true, loaded: len(b.Items), problem: problem})
	}
	win := a.win
	if a.disk == nil {
		fallback("")
		return
	}
	if win == nil {
		fallback("窗口上下文不可用")
		return
	}
	disk := a.disk
	run := a.searchCache
	if run == nil {
		run = disk.Search
	}
	ac, folder := b.Account, b.Folder
	loaded := append([]mc.Summary(nil), b.Items...)
	scope := mailcache.Scope(ac)
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	a.search.Set(&searchView{query: query, loading: true})
	go func() {
		result, err := run(ctx, ac, folder, raw, mailcache.SearchLimit)
		win.Post(func() {
			if a.searchSerial != id {
				return
			}
			a.searchCancel = nil
			cancel()
			cur := a.box.Peek()
			if cur.Account.ID != ac.ID || cur.Folder != folder || mailcache.Scope(cur.Account) != scope {
				a.search.Set(nil)
				return
			}
			if err != nil {
				items := filterLoaded(loaded, query)
				a.search.Set(&searchView{query: query, items: items, total: len(items), cached: len(loaded),
					fallback: true, loaded: len(loaded), problem: err.Error()})
				return
			}
			items := result.Items
			if items == nil {
				items = []mc.Summary{}
			}
			a.search.Set(&searchView{query: query, items: items, total: result.Total, cached: result.Cached, truncated: result.Truncated})
		})
	}()
}

// listed reports whether a message is visible in the loaded page or in the
// current search results. A reader kept open after clearing a query is
// deliberately not enough for refresh and inline-reply disappearance checks.
func (a *app) listed(b *mailbox, k key) bool {
	if k.UID == 0 {
		return false
	}
	if b.find(k) >= 0 {
		return true
	}
	if sv := a.search.Peek(); sv != nil {
		for _, s := range sv.items {
			if b.key(s) == k {
				return true
			}
		}
	}
	return false
}

// locate resolves an action target from the loaded page, then from search
// results, the pinned selection and the open message.
func (a *app) locate(k key) (mc.Summary, bool) {
	b := a.box.Peek()
	if j := b.find(k); j >= 0 {
		return b.Items[j], true
	}
	if sv := a.search.Peek(); sv != nil {
		for _, s := range sv.items {
			if b.key(s) == k {
				return s, true
			}
		}
	}
	if p := a.picked.Peek(); p != nil && b.key(*p) == k {
		return *p, true
	}
	if m := a.message.Peek(); m != nil && b.key(m.Summary) == k {
		return m.Summary, true
	}
	return mc.Summary{}, false
}

// resolveSelection is the reactive form of locate used while reading.
func resolveSelection(b *mailbox, sv *searchView, picked *mc.Summary, m *mc.Message, k key) (mc.Summary, bool) {
	if j := b.find(k); j >= 0 {
		return b.Items[j], true
	}
	if sv != nil {
		for _, s := range sv.items {
			if b.key(s) == k {
				return s, true
			}
		}
	}
	if picked != nil && b.key(*picked) == k {
		return *picked, true
	}
	if m != nil && b.key(m.Summary) == k {
		return m.Summary, true
	}
	return mc.Summary{}, false
}

func (a *app) searchIndex(k key) int {
	b := a.box.Peek()
	sv := a.search.Peek()
	if sv == nil {
		return -1
	}
	for i, s := range sv.items {
		if b.key(s) == k {
			return i
		}
	}
	return -1
}

func (a *app) searchSetSeen(k key, seen bool) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	sv := a.search.Peek()
	if sv.items[i].Seen == seen {
		return
	}
	cp := sv.clone()
	cp.items[i].Seen = seen
	a.search.Set(cp)
}

func (a *app) searchSetCached(k key, cached bool) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	sv := a.search.Peek()
	if sv.items[i].Cached == cached {
		return
	}
	cp := sv.clone()
	cp.items[i].Cached = cached
	a.search.Set(cp)
}

func (a *app) searchReplace(k key, s mc.Summary) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	cp := a.search.Peek().clone()
	cp.items[i] = s
	a.search.Set(cp)
}

// searchRemove drops a moved or deleted hit and keeps the counts truthful.
func (a *app) searchRemove(k key) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	cp := a.search.Peek().clone()
	cp.items = append(cp.items[:i], cp.items[i+1:]...)
	if cp.total > 0 {
		cp.total--
	}
	if cp.cached > 0 {
		cp.cached--
	}
	if cp.fallback && cp.loaded > 0 {
		cp.loaded--
	}
	cp.truncated = cp.total > len(cp.items)
	a.search.Set(cp)
}

// reconcileSearch refreshes visible hits that are also in the newly published
// loaded page, so prefetch backfills and refreshed flags reach the results.
func (a *app) reconcileSearch(b *mailbox) {
	sv := a.search.Peek()
	if sv == nil || len(sv.items) == 0 {
		return
	}
	var cp *searchView
	for i, s := range sv.items {
		j := b.find(b.key(s))
		if j < 0 || b.Items[j] == s {
			continue
		}
		if cp == nil {
			cp = sv.clone()
		}
		cp.items[i] = b.Items[j]
	}
	if cp != nil {
		a.search.Set(cp)
	}
}

// pinPicked remembers the summary of the chosen message so the reader can
// keep showing a search hit after the query is cleared.
func (a *app) pinPicked(k key, s mc.Summary) {
	if k.UID == 0 {
		if a.picked.Peek() != nil {
			a.picked.Set(nil)
		}
		return
	}
	cp := s
	if p := a.picked.Peek(); p != nil && *p == cp {
		return
	}
	a.picked.Set(&cp)
}

func (a *app) updatePicked(k key, fn func(*mc.Summary)) {
	p := a.picked.Peek()
	if p == nil || a.box.Peek().key(*p) != k {
		return
	}
	cp := *p
	fn(&cp)
	a.picked.Set(&cp)
}

// syncPicked follows selection changes. A picked message that is no longer
// listed is retained for the reader, but never for publish's presence tests.
func (a *app) syncPicked(k key) {
	if k.UID == 0 {
		a.pinPicked(k, mc.Summary{})
		return
	}
	b := a.box.Peek()
	if s, ok := resolveSelection(b, a.search.Peek(), nil, a.message.Peek(), k); ok {
		a.pinPicked(k, s)
		return
	}
	if p := a.picked.Peek(); p != nil && b.key(*p) != k {
		a.picked.Set(nil)
	}
}

func (a *app) listStats() string {
	sv := a.search.Get()
	if sv == nil {
		b := a.box.Get()
		n := 0
		for _, item := range b.Items {
			if item.Cached {
				n++
			}
		}
		return fmt.Sprintf("已加载 %d 封    ·    可离线阅读 %d 封", len(b.Items), n)
	}
	if sv.loading {
		return "正在搜索当前文件夹的已缓存邮件…"
	}
	if sv.fallback {
		if sv.total == 0 {
			return fmt.Sprintf("本地缓存不可用，仅搜索已加载的 %d 封摘要，没有匹配项", sv.loaded)
		}
		return fmt.Sprintf("找到 %d 封（本地缓存不可用，仅搜索已加载的 %d 封摘要）", sv.total, sv.loaded)
	}
	if sv.cached == 0 {
		return "当前文件夹没有已缓存邮件 · 仅可搜索已缓存内容"
	}
	if sv.truncated {
		return fmt.Sprintf("找到 %d 封，显示最新 %d 封（已截断，最多显示 %d 封） · 当前文件夹已缓存 %d 封", sv.total, len(sv.items), mailcache.SearchLimit, sv.cached)
	}
	if sv.total == 0 {
		return fmt.Sprintf("没有找到匹配项 · 已搜索当前文件夹已缓存的 %d 封邮件", sv.cached)
	}
	return fmt.Sprintf("找到 %d 封 · 搜索范围：当前文件夹已缓存的 %d 封邮件", sv.total, sv.cached)
}

func (a *app) listEmptyText() string {
	b := a.box.Get()
	if b.Account.ID == "" {
		return "尚未添加邮箱"
	}
	if sv := a.search.Get(); sv != nil {
		switch {
		case sv.loading:
			return "正在搜索已缓存邮件…"
		case sv.fallback && sv.total == 0:
			if sv.loaded == 0 {
				return "本地缓存不可用，没有已加载的摘要可搜索"
			}
			return "本地缓存不可用，已加载的摘要中没有匹配项"
		case sv.total > 0:
			return ""
		case sv.cached == 0:
			return "当前文件夹没有已缓存邮件"
		default:
			return "没有匹配的邮件"
		}
	}
	if a.status.Get() == "同步…" {
		return "正在同步…"
	}
	if strings.HasPrefix(a.status.Get(), "同步失败") {
		return "未能加载邮件"
	}
	return "当前文件夹为空"
}

func (a *app) listEmptyHint() string {
	sv := a.search.Get()
	if sv == nil || sv.loading || sv.total > 0 {
		return ""
	}
	if sv.fallback {
		return "本地缓存不可用，仅匹配当前已加载摘要的主题、发件人、收件人和抄送"
	}
	if sv.cached == 0 {
		return "只能搜索已经同步并缓存的邮件"
	}
	return fmt.Sprintf("范围：当前文件夹已缓存的 %d 封邮件", sv.cached)
}
