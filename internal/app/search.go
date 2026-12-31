package app

import (
	"context"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

func matchesSummaryText(s mail.Summary, query string) bool {
	for _, field := range []string{s.Subject, s.From, s.To, s.Cc} {
		if strings.Contains(storage.NormalizeSearch(field), query) {
			return true
		}
	}
	return false
}

func filterLoaded(items []mail.Summary, query storage.LocalQuery) []mail.Summary {
	out := []mail.Summary{}
	for _, s := range items {
		if query.Unread && s.Seen || query.HasAttachment && !s.HasAttachments ||
			query.After != nil && s.Date.Unix() < *query.After || query.Before != nil && s.Date.Unix() >= *query.Before {
			continue
		}
		if matchesSummaryText(s, query.Text) && strings.Contains(storage.NormalizeSearch(s.From), storage.NormalizeSearch(query.From)) &&
			strings.Contains(storage.NormalizeSearch(s.To), storage.NormalizeSearch(query.To)) &&
			strings.Contains(storage.NormalizeSearch(s.Subject), storage.NormalizeSearch(query.Subject)) {
			out = append(out, s)
		}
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
	a.Filters.Set(view.SearchFilters{})
	a.stopSearch()
	if a.Search.Peek() != nil {
		a.Search.Set(nil)
	}
}

// searchChanged starts a new local query. Only the newest generation may
// publish; database work and cancellation stay off the UI thread.
func (a *app) searchChanged(raw string) {
	a.stopSearch()
	id := a.searchSerial
	query := storage.NormalizeSearch(raw)
	b := *a.Box.Peek()
	filters := a.Filters.Peek()
	options := storage.LocalQuery{Text: query, From: filters.From, To: filters.To, Subject: filters.Subject, Unread: filters.Unread, HasAttachment: filters.Attachments, Limit: storage.SearchLimit}
	if filters.Today {
		now := time.Now()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		before, after := start.AddDate(0, 0, 1).Unix(), start.Unix()
		options.After, options.Before = &after, &before
	}
	if query == "" && filters == (view.SearchFilters{}) {
		if a.Search.Peek() != nil {
			a.Search.Set(nil)
		}
		return
	}
	if a.Search.Peek() == nil && a.SearchScroll != nil {
		a.SearchScroll.ScrollTo(0, 0)
	}
	fallback := func(problem string) {
		items := filterLoaded(b.Items, options)
		a.Search.Set(&searchView{Query: query, Items: items, Total: len(items), Cached: len(b.Items),
			Fallback: true, Loaded: len(b.Items), Problem: problem})
	}
	win := a.Win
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
	loaded := append([]mail.Summary(nil), b.Items...)
	scope := storage.Scope(ac)
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	a.Search.Set(&searchView{Query: query, Loading: true})
	go func() {
		var result storage.SearchResult
		var err error
		if filters == (view.SearchFilters{}) {
			result, err = run(ctx, ac, folder, raw, storage.SearchLimit)
		} else {
			result, err = disk.SearchFolder(ctx, ac, folder, options)
		}
		win.Post(func() {
			if a.searchSerial != id {
				return
			}
			a.searchCancel = nil
			cancel()
			cur := a.Box.Peek()
			if cur.Account.ID != ac.ID || cur.Folder != folder || storage.Scope(cur.Account) != scope {
				a.Search.Set(nil)
				return
			}
			if err != nil {
				items := filterLoaded(loaded, options)
				a.Search.Set(&searchView{Query: query, Items: items, Total: len(items), Cached: len(loaded),
					Fallback: true, Loaded: len(loaded), Problem: err.Error()})
				return
			}
			items := result.Items
			if items == nil {
				items = []mail.Summary{}
			}
			a.Search.Set(&searchView{Query: query, Items: items, Snippets: result.Snippets, Total: result.Total, Cached: result.Cached, Truncated: result.Truncated})
		})
	}()
}

// Only this explicit action sends a user query to the provider.
func (a *app) searchRemote(raw string) {
	b := *a.Box.Peek()
	provider, ok := a.client.Backend(b.Account).(protocol.RemoteSearcher)
	if !ok || a.Win == nil || strings.TrimSpace(raw) == "" || a.Filters.Peek() != (view.SearchFilters{}) {
		return
	}
	a.stopSearch()
	id, win := a.searchSerial, a.Win
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	a.Search.Set(&searchView{Query: raw, Remote: true, Loading: true})
	go func() {
		defer cancel()
		page, err := provider.Search(ctx, b.Folder, raw)
		win.Post(func() {
			if id != a.searchSerial {
				return
			}
			a.searchCancel = nil
			current := a.Box.Peek()
			if current.Folder != b.Folder || storage.Scope(current.Account) != storage.Scope(b.Account) {
				return
			}
			result := &searchView{Query: raw, Remote: true, Items: page.Items, Total: len(page.Items), Truncated: page.More}
			if err != nil {
				result.Problem = err.Error()
			}
			a.Search.Set(result)
		})
	}()
}

// listed reports whether a message is visible in the loaded page or in the
// current search results. A reader kept open after clearing a query is
// deliberately not enough for refresh and current-list presence checks.
func (a *app) listed(b *mailbox, k key) bool {
	if k.UID == 0 {
		return false
	}
	if b.Find(k) >= 0 {
		return true
	}
	if sv := a.Search.Peek(); sv != nil {
		for _, s := range sv.Items {
			if b.Key(s) == k {
				return true
			}
		}
	}
	return false
}

// locate resolves an action target from the loaded page, then from search
// results, the pinned selection and the open message.
func (a *app) locate(k key) (mail.Summary, bool) {
	b := a.Box.Peek()
	if j := b.Find(k); j >= 0 {
		return b.Items[j], true
	}
	if sv := a.Search.Peek(); sv != nil {
		for _, s := range sv.Items {
			if b.Key(s) == k {
				return s, true
			}
		}
	}
	if p := a.Picked.Peek(); p != nil && b.Key(*p) == k {
		return *p, true
	}
	if m := a.Message.Peek(); m != nil && b.Key(m.Summary) == k {
		return m.Summary, true
	}
	return mail.Summary{}, false
}

func (a *app) searchIndex(k key) int {
	b := a.Box.Peek()
	sv := a.Search.Peek()
	if sv == nil {
		return -1
	}
	for i, s := range sv.Items {
		if b.Key(s) == k {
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
	sv := a.Search.Peek()
	if sv.Items[i].Seen == seen {
		return
	}
	cp := sv.Clone()
	if seen && a.Filters.Peek().Unread && !sv.Remote {
		cp.Items = append(cp.Items[:i], cp.Items[i+1:]...)
		cp.Total--
		cp.Truncated = cp.Total > len(cp.Items)
	} else {
		cp.Items[i].Seen = seen
	}
	a.Search.Set(cp)
}

func (a *app) searchSetCached(k key, cached bool) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	sv := a.Search.Peek()
	if sv.Items[i].Cached == cached {
		return
	}
	cp := sv.Clone()
	cp.Items[i].Cached = cached
	a.Search.Set(cp)
}

func (a *app) searchReplace(k key, s mail.Summary) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	cp := a.Search.Peek().Clone()
	cp.Items[i] = s
	a.Search.Set(cp)
}

// searchRemove drops a moved or deleted hit and keeps the counts truthful.
func (a *app) searchRemove(k key) {
	i := a.searchIndex(k)
	if i < 0 {
		return
	}
	cp := a.Search.Peek().Clone()
	cp.Items = append(cp.Items[:i], cp.Items[i+1:]...)
	if cp.Total > 0 {
		cp.Total--
	}
	if cp.Cached > 0 {
		cp.Cached--
	}
	if cp.Fallback && cp.Loaded > 0 {
		cp.Loaded--
	}
	cp.Truncated = cp.Total > len(cp.Items)
	a.Search.Set(cp)
}

// reconcileSearch refreshes visible hits that are also in the newly published
// loaded page, so prefetch backfills and refreshed flags reach the results.
func (a *app) reconcileSearch(b *mailbox) {
	sv := a.Search.Peek()
	if sv == nil || len(sv.Items) == 0 {
		return
	}
	var cp *searchView
	for i, s := range sv.Items {
		j := b.Find(b.Key(s))
		if j < 0 || b.Items[j] == s {
			continue
		}
		if cp == nil {
			cp = sv.Clone()
		}
		cp.Items[i] = b.Items[j]
	}
	if cp != nil {
		a.Search.Set(cp)
	}
}

// pinPicked remembers the summary of the chosen message so the reader can
// keep showing a search hit after the query is cleared.
func (a *app) pinPicked(k key, s mail.Summary) {
	if k.UID == 0 {
		if a.Picked.Peek() != nil {
			a.Picked.Set(nil)
		}
		return
	}
	cp := s
	if p := a.Picked.Peek(); p != nil && *p == cp {
		return
	}
	a.Picked.Set(&cp)
}

func (a *app) updatePicked(k key, fn func(*mail.Summary)) {
	p := a.Picked.Peek()
	if p == nil || a.Box.Peek().Key(*p) != k {
		return
	}
	cp := *p
	fn(&cp)
	a.Picked.Set(&cp)
}

// syncPicked follows selection changes. A picked message that is no longer
// listed is retained for the reader, but never for publish's presence tests.
func (a *app) syncPicked(k key) {
	if k.UID == 0 {
		a.pinPicked(k, mail.Summary{})
		return
	}
	b := a.Box.Peek()
	if s, ok := view.ResolveSelection(b, a.Search.Peek(), nil, a.Message.Peek(), k); ok {
		a.pinPicked(k, s)
		return
	}
	if p := a.Picked.Peek(); p != nil && b.Key(*p) != k {
		a.Picked.Set(nil)
	}
}
