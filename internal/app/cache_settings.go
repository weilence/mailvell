package app

import (
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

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
	a.disk.SetCacheLimits(cacheLimits(*a.Config.Peek()))
}
