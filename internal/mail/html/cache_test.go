package mailhtml

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestImageExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sent := now.Add(-time.Second)
	for _, tc := range []struct {
		control, age string
		date         int
		want         int
	}{
		{"private, MAX-AGE=60, must-revalidate", "5", -2, 54},
		{"max-age=60", "1", -30, 30},
		{"", "2", -10, 90},
		{"public, immutable, max-age=200", "", 0, 199},
		{"no-store, max-age=10", "", 0, 0},
		{"no-cache", "", 0, 0},
		{"max-age=0", "", 0, 0},
		{"max-age=5", "4", 0, 0},
		{"max-age=60, max-age=30", "", 0, 0},
		{"max-age=invalid", "", 0, 0},
		{"max-age=60", "-1", 0, 0},
		{"max-age=60, unknown", "", 0, 0},
	} {
		h := http.Header{}
		h.Set("Date", now.Add(time.Duration(tc.date)*time.Second).Format(http.TimeFormat))
		h.Set("Expires", now.Add(90*time.Second).Format(http.TimeFormat))
		if tc.age != "" {
			h.Set("Age", tc.age)
		}
		if tc.control != "" {
			h.Set("Cache-Control", tc.control)
		}
		got := imageExpiry(h, sent, now)
		var want time.Time
		if tc.want != 0 {
			want = now.Add(time.Duration(tc.want) * time.Second)
		}
		if !got.Equal(want) {
			t.Errorf("%+v got %v want %v", tc, got, want)
		}
	}
	for _, h := range []http.Header{
		{}, {"Cache-Control": {"max-age=60", "no-store"}},
		{"Cache-Control": {"max-age=60"}, "Vary": {"Accept"}},
		{"Cache-Control": {"max-age=60"}, "Date": {"invalid"}},
		{"Cache-Control": {"max-age=60"}, "Age": {"5", "6"}},
	} {
		if !imageExpiry(h, sent, now).IsZero() {
			t.Error("cached", h)
		}
	}
}

func TestImageCacheEviction(t *testing.T) {
	var cache imageCache
	now := time.Now()
	key := func(i int) imageKey { return imageKey{"box", strconv.Itoa(i)} }
	for i := range maxCachedImages {
		cache.put(cachedImage{key: key(i), image: imageData{data: []byte{1}}, meta: imageMeta{Until: now.Add(time.Hour)}})
	}
	cache.get(key(0), now)
	cache.put(cachedImage{key: key(maxCachedImages), image: imageData{data: []byte{2}}, meta: imageMeta{Until: now.Add(time.Hour)}})
	if len(cache.items) != maxCachedImages || cache.items[key(1)] != nil || cache.items[key(0)] == nil {
		t.Fatal("wrong LRU order")
	}
	if _, ok := cache.get(key(0), now.Add(time.Hour)); ok || cache.items[key(0)] != nil {
		t.Fatal("expired entry retained")
	}
	data := make([]byte, maxImage)
	for i := range 13 {
		cache.put(cachedImage{key: key(i), image: imageData{data: data}, meta: imageMeta{Until: now.Add(time.Hour)}})
	}
	if len(cache.items) != 12 || cache.items[key(0)] != nil || cache.bytes > maxCachedImageBytes {
		t.Fatal("byte limit", len(cache.items), cache.bytes)
	}
}

func TestImageCacheReopen(t *testing.T) {
	png := testPNG(t)
	var hits atomic.Int32
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	defer s.Close()
	s.transport = fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=3600")
		w.Write(png)
	})
	id := 0
	open := func(scope, path string, pixel bool, want int32) {
		t.Helper()
		id++
		grant := s.Select(id, map[int]ImageAccess{id: {Scope: scope, Mode: mc.ImageSmart}})[id]
		s.Replace(id, grant, map[string]ImageResource{"img": {URL: "http://images.example/" + path, HiddenPixel: pixel}})
		s.Show(id)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "mailvell-resource://localhost/img", nil))
		if hits.Load() != want || w.Header().Get("Cache-Control") != "no-store" || (pixel && w.Code != 404) || (!pixel && !bytes.Equal(w.Body.Bytes(), png)) {
			t.Fatalf("card %d status %d requests %d want %d", id, w.Code, hits.Load(), want)
		}
	}
	open("a", "one", false, 1)
	open("a", "two", false, 2)
	open("a", "one", false, 2)
	open("a", "one", true, 2)
	if u := s.TrackerUpdates(); len(u) != 1 || len(u[0].Blocked) != 1 {
		t.Fatal("missed hidden pixel")
	}
	open("a", "one?v=2", false, 3)
	open("b", "one", false, 4)
	s.Select(0, nil)
	s.RetainImageScopes(map[string]bool{"b": true})
	open("b", "one", false, 4)
	open("a", "one", false, 5)
}

func TestImageCacheRedirects(t *testing.T) {
	png := testPNG(t)
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var hits atomic.Int32
			tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Cache-Control", "max-age=3600")
				switch r.URL.Path {
				case "/short":
					w.Header().Set("Cache-Control", "max-age=60")
					http.Redirect(w, r, "/img", status)
				case "/no-store":
					w.Header().Set("Cache-Control", "no-store")
					http.Redirect(w, r, "/img", status)
				case "/unset":
					w.Header().Del("Cache-Control")
					http.Redirect(w, r, "/img", status)
				case "/tracker":
					http.Redirect(w, r, "/wf/open?upn=test", status)
				case "/final":
					http.Redirect(w, r, "/private", status)
				case "/private":
					w.Header().Set("Cache-Control", "no-cache")
					w.Write(png)
				default:
					w.Write(png)
				}
			})
			s := &Images{transport: tr, slots: make(chan struct{}, 6)}
			card := &imageCard{ctx: t.Context(), access: ImageAccess{Scope: "a", Mode: mc.ImageAll}}
			for _, path := range []string{"short", "no-store", "unset", "tracker", "final"} {
				hits.Store(0)
				raw := "http://images.example/" + path
				for range 2 {
					_, err := s.download(&resource{card: card, url: raw})
					if err != nil {
						t.Fatal(err)
					}
				}
				if path == "short" {
					entry := s.cache.items[imageKey{"a", raw}]
					if hits.Load() != 2 || entry == nil || time.Until(entry.Value.(cachedImage).meta.Until) > time.Minute {
						t.Fatal("redirect lifetime")
					}
				} else if hits.Load() != 4 {
					t.Error(path, hits.Load())
				}
			}
			if len(s.cache.items) != 1 {
				t.Fatal("cached extra resource")
			}
		})
	}
}

func TestImageCacheNeverStoresExceptionsOrFailures(t *testing.T) {
	png := testPNG(t)
	var hits atomic.Int32
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Cache-Control", "max-age=60")
		if r.URL.Path == "/bad" {
			w.Write([]byte("invalid"))
			return
		}
		w.Write(png)
	})
	s := &Images{transport: tr, slots: make(chan struct{}, 1)}
	const raw = "http://images.example/receipt"
	card := &imageCard{ctx: t.Context(), access: ImageAccess{Scope: "a", Mode: mc.ImageSmart}, pixels: map[string]bool{raw: true}}
	item := &resource{card: card, url: raw, exception: raw}
	if _, err := s.download(item); err != nil {
		t.Fatal(err)
	}
	item.exception = ""
	card.access.Hosts = []string{"images.example"}
	if _, err := s.download(item); err != nil {
		t.Fatal(err)
	}
	card.access.Hosts = nil
	if _, err := s.download(item); err == nil {
		t.Fatal("reused exception")
	}
	item.url = "http://images.example/bad"
	if _, err := s.download(item); err == nil || hits.Load() != 3 || len(s.cache.items) != 0 {
		t.Fatal(err, hits.Load(), s.cache.items)
	}
}

func TestImageCacheExpiredRedirectRestartsAtOrigin(t *testing.T) {
	png := testPNG(t)
	var count atomic.Int32
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "max-age=60")
		switch r.URL.Path {
		case "/logo":
			if count.Add(1) == 1 {
				http.Redirect(w, r, "/image", 302)
			} else {
				http.Redirect(w, r, "/wf/open?upn=test", 302)
			}
		case "/image":
			w.Write(png)
		default:
			t.Error("unexpected request", r.URL.Path)
		}
	})
	s := &Images{transport: tr, slots: make(chan struct{}, 1)}
	card := &imageCard{ctx: t.Context(), access: ImageAccess{Scope: "a", Mode: mc.ImageSmart}}
	item := &resource{card: card, url: "http://images.example/logo"}
	if _, err := s.download(item); err != nil {
		t.Fatal(err)
	}
	key := imageKey{"a", item.url}
	entry := s.cache.items[key].Value.(cachedImage)
	entry.meta.Until = time.Now().Add(-time.Minute)
	s.cache.items[key].Value = entry
	_, err := s.download(item)
	if _, ok := err.(*trackerHit); !ok || count.Load() != 2 || len(s.cache.items) != 0 {
		t.Fatal(err, count.Load())
	}
}
