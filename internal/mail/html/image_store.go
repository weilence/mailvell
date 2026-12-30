package mailhtml

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Only authorized images enter the store. Neither redirects nor the
// card's temporary protocol URLs are persisted.
type ImageStore interface {
	ImageEpoch() uint64
	ReadRemoteImage(context.Context, string, string) ([]byte, []byte, error)
	WriteRemoteImage(context.Context, string, string, []byte, []byte, uint64) error
}

func (s *Images) SetImageStore(store ImageStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disk = store
	s.cache = imageCache{}
	if store != nil {
		s.epoch = store.ImageEpoch()
	}
}

type imageMeta struct {
	Until                            time.Time
	Target, Checksum                 [32]byte
	ETag, Modified, Control, Expires string
}

func (m imageMeta) canValidate() bool { return m.ETag != "" || m.Modified != "" }

func (s *Images) lookup(ctx context.Context, key imageKey) (cachedImage, uint64) {
	s.mu.Lock()
	disk := s.disk
	if disk != nil && disk.ImageEpoch() != s.epoch {
		s.cache = imageCache{}
		s.epoch = disk.ImageEpoch()
	}
	epoch := s.epoch
	if entry, ok := s.cache.get(key, time.Now()); ok {
		s.mu.Unlock()
		return entry, epoch
	}
	s.mu.Unlock()
	if disk == nil {
		return cachedImage{}, epoch
	}
	meta, data, err := disk.ReadRemoteImage(ctx, key.scope, key.url)
	var m imageMeta
	if err != nil || len(data) > maxImage || json.Unmarshal(meta, &m) != nil || (!time.Now().Before(m.Until) && !m.canValidate()) || sha256.Sum256(data) != m.Checksum {
		return cachedImage{}, epoch
	}
	image, err := validateImage(data)
	if err != nil {
		return cachedImage{}, epoch
	}
	entry := cachedImage{key, image, m}
	if time.Now().Before(m.Until) {
		s.remember(ctx, entry, epoch, false)
	}
	return entry, epoch
}

func (s *Images) remember(ctx context.Context, entry cachedImage, epoch uint64, persist bool) {
	s.mu.Lock()
	disk := s.disk
	if ctx.Err() != nil || disk != nil && disk.ImageEpoch() != epoch {
		s.mu.Unlock()
		return
	}
	key := entry.key
	if entry.image.data != nil {
		s.cache.put(entry)
	} else if e := s.cache.items[key]; e != nil {
		s.cache.remove(e)
	}
	s.mu.Unlock()
	if persist && disk != nil {
		entry.meta.Checksum = sha256.Sum256(entry.image.data)
		meta, _ := json.Marshal(entry.meta)
		_ = disk.WriteRemoteImage(ctx, key.scope, key.url, meta, entry.image.data, epoch)
	}
}

func staticImage(u *url.URL) bool {
	if u.RawQuery != "" || u.ForceQuery {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return true
	}
	return false
}

// A missing lifetime is distinct from an explicit revalidation requirement.
func responseMeta(res hopResult, target string, heuristic bool) (imageMeta, bool) {
	h := res.header
	if len(h.Values("Vary")) > 0 || len(h.Values("ETag")) > 1 || len(h.Values("Last-Modified")) > 1 {
		return imageMeta{}, false
	}
	m := imageMeta{Target: sha256.Sum256([]byte(target)), ETag: h.Get("ETag"), Modified: h.Get("Last-Modified"), Control: strings.Join(h.Values("Cache-Control"), ","), Expires: h.Get("Expires")}
	tag := strings.TrimPrefix(m.ETag, "W/")
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' || strings.ContainsAny(tag[1:len(tag)-1], "\r\n\"") {
		m.ETag = ""
	}
	if _, err := http.ParseTime(m.Modified); err != nil {
		m.Modified = ""
	}
	maxAge := false
	revalidate := false
	for _, line := range h.Values("Cache-Control") {
		for directive := range strings.SplitSeq(line, ",") {
			name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(directive)), "=")
			switch name {
			case "max-age":
				if maxAge {
					return imageMeta{}, false
				}
				maxAge = true
			case "no-cache":
				revalidate = true
			case "public", "private", "must-revalidate", "immutable", "no-transform":
			default:
				return imageMeta{}, false
			}
		}
	}
	if !revalidate {
		if !maxAge && len(h.Values("Expires")) == 0 && heuristic && len(h.Values("Set-Cookie")) == 0 {
			h = h.Clone()
			h.Add("Cache-Control", "max-age=600")
		}
		m.Until = imageExpiry(h, res.sent, res.received)
	}
	return m, !m.Until.IsZero() || m.canValidate()
}

func (m imageMeta) merge304(h http.Header) (http.Header, error) {
	if !m.canValidate() || h.Get("ETag") != "" && m.ETag != "" && h.Get("ETag") != m.ETag {
		return nil, errBlocked
	}
	h = h.Clone()
	for k, v := range map[string]string{"ETag": m.ETag, "Last-Modified": m.Modified, "Cache-Control": m.Control, "Expires": m.Expires} {
		if v != "" && len(h.Values(k)) == 0 {
			h.Set(k, v)
		}
	}
	return h, nil
}
