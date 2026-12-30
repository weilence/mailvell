package mailhtml

import (
	"container/list"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxCachedImages     = 2048
	maxCachedImageBytes = 64 << 20
)

// Owned by the reader under Images.mu. No page IDs or permissions survive
// here. The active card may still hold the same immutable bytes after eviction.
type imageCache struct {
	items map[imageKey]*list.Element
	order list.List
	bytes int
}

type imageKey struct{ scope, url string }

type cachedImage struct {
	key   imageKey
	image imageData
	meta  imageMeta
}

func (entry cachedImage) size() int {
	m := entry.meta
	return cap(entry.image.data) + len(entry.key.url) + len(m.ETag) + len(m.Modified) + len(m.Control) + len(m.Expires)
}

func (c *imageCache) remove(e *list.Element) {
	entry := c.order.Remove(e).(cachedImage)
	delete(c.items, entry.key)
	c.bytes -= entry.size()
}

func (c *imageCache) get(key imageKey, now time.Time) (cachedImage, bool) {
	e := c.items[key]
	if e == nil {
		return cachedImage{}, false
	}
	entry := e.Value.(cachedImage)
	if !now.Before(entry.meta.Until) && !entry.meta.canValidate() {
		c.remove(e)
		return cachedImage{}, false
	}
	c.order.MoveToFront(e)
	return entry, true
}

func (c *imageCache) put(entry cachedImage) {
	key := entry.key
	if c.items == nil {
		c.items = make(map[imageKey]*list.Element)
	}
	if prev := c.items[key]; prev != nil {
		c.remove(prev)
	}
	c.items[key] = c.order.PushFront(entry)
	c.bytes += entry.size()
	for c.bytes > maxCachedImageBytes || c.order.Len() > maxCachedImages {
		c.remove(c.order.Back())
	}
}

// RetainImageScopes drops deleted accounts and accounts pointed at new servers.
func (s *Images) RetainImageScopes(scopes map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, access := range s.access {
		if !scopes[access.Scope] {
			s.remove(id)
			delete(s.access, id)
		}
	}
	for key, e := range s.cache.items {
		if !scopes[key.scope] {
			s.cache.remove(e)
		}
	}
}

// Compute freshness from an explicit lifetime, accounting for time in transit.
func imageExpiry(h http.Header, sent, received time.Time) time.Time {
	if len(h.Values("Vary")) != 0 || len(h.Values("Date")) > 1 || len(h.Values("Age")) > 1 {
		return time.Time{}
	}
	date := received
	if len(h.Values("Date")) != 0 {
		var err error
		date, err = http.ParseTime(h.Get("Date"))
		if err != nil {
			return time.Time{}
		}
	}
	var age time.Duration
	if len(h.Values("Age")) != 0 {
		n, err := strconv.ParseUint(h.Get("Age"), 10, 32)
		if err != nil {
			return time.Time{}
		}
		age = time.Duration(n) * time.Second
	}
	var lifetime time.Duration
	for _, line := range h.Values("Cache-Control") {
		for directive := range strings.SplitSeq(line, ",") {
			name, value, hasValue := strings.Cut(strings.TrimSpace(directive), "=")
			switch strings.ToLower(name) {
			case "max-age":
				n, err := strconv.ParseUint(value, 10, 32)
				if err != nil || n == 0 || lifetime != 0 {
					return time.Time{}
				}
				lifetime = time.Duration(n) * time.Second
			case "private", "public", "must-revalidate", "immutable", "no-transform":
				if hasValue {
					return time.Time{}
				}
			default:
				return time.Time{}
			}
		}
	}
	if lifetime == 0 {
		if len(h.Values("Expires")) != 1 {
			return time.Time{}
		}
		expires, err := http.ParseTime(h.Get("Expires"))
		if err != nil {
			return time.Time{}
		}
		lifetime = expires.Sub(date)
	}
	// RFC 9111 §4.2.3. Reading the body consumes freshness as well.
	age = max(received.Sub(date), age+received.Sub(sent))
	if lifetime <= age {
		return time.Time{}
	}
	return received.Add(lifetime - age)
}
