package mailcache

import (
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// SetCacheLimits replaces the per-account body budgets keyed by Scope(a).
// Non-positive limits fall back to mc.DefaultCacheLimit. Changing limits does
// not evict by itself; call Trim to enforce the new budgets.
func (c *Cache) SetCacheLimits(limits map[string]int64) {
	next := make(map[string]int64, len(limits))
	for scope, limit := range limits {
		if limit > 0 && limit != mc.DefaultCacheLimit {
			next[scope] = limit
		}
	}
	c.limitMu.Lock()
	c.limits = next
	c.limitMu.Unlock()
}

// SetCacheLimit sets one account's body budget in bytes. A non-positive limit
// restores mc.DefaultCacheLimit. Call Trim to enforce it.
func (c *Cache) SetCacheLimit(a mc.Account, limit int64) {
	c.limitMu.Lock()
	defer c.limitMu.Unlock()
	if c.limits == nil {
		c.limits = map[string]int64{}
	}
	scope := Scope(a)
	if limit > 0 && limit != mc.DefaultCacheLimit {
		c.limits[scope] = limit
	} else {
		delete(c.limits, scope)
	}
}

func (c *Cache) limitsSnapshot() map[string]int64 {
	c.limitMu.RLock()
	out := make(map[string]int64, len(c.limits))
	for scope, limit := range c.limits {
		out[scope] = limit
	}
	c.limitMu.RUnlock()
	return out
}
