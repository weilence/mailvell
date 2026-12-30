package mailhtml

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Register before MyGo creates any windows. Unknown callers never reach
// the network, even if another window knows a valid resource URL.
var pages sync.Map // *mygo.Page -> *Images
var protocolErr = protocol.HandleFunc(imageScheme, func(w http.ResponseWriter, r *http.Request) {
	session, ok := pages.Load(mygo.CallerPage(r.Context()))
	if !ok {
		http.NotFound(w, r)
		return
	}
	session.(*Images).ServeHTTP(w, r)
})

type resource struct {
	card      *imageCard
	url       string
	exception string
	once      sync.Once
	result    imageData
}

type ImageAccess struct {
	Mode, Sender string
	Hosts        []string
}

// Revocation invalidates the old URLs and cancels outstanding downloads.
// Adding a source can reuse the page and retry only affected images.
func (a ImageAccess) retains(old ImageAccess) bool {
	if a.Mode != old.Mode || a.Sender != old.Sender {
		return false
	}
	for _, host := range old.Hosts {
		if !slices.Contains(a.Hosts, host) {
			return false
		}
	}
	return true
}

type imageCard struct {
	sender  string
	access  ImageAccess
	ctx     context.Context
	cancel  context.CancelFunc
	bytes   int
	keys    map[string]struct{}
	pixels  map[string]bool
	failed  map[string]string
	blocked map[string]*blockedImage
	changed bool
	retry   map[string]string
}

// Images owns one ephemeral reader's grants and connection pool.
type Images struct {
	mu          sync.Mutex
	page        *mygo.Page
	transport   *http.Transport
	slots       chan struct{}
	thread      int
	serial      uint64
	changes     chan struct{}
	nextTracker int
	access      map[int]ImageAccess
	grants      map[int]uint64
	shown       chan struct{}
	resources   map[string]*resource
	cards       map[int]*imageCard
	bytes       int
}

func NewImages(page *mygo.Page, p mc.ImageProxySettings) *Images {
	s := &Images{
		page: page, changes: make(chan struct{}, 1), transport: imageTransport(p), slots: make(chan struct{}, 6),
		resources: map[string]*resource{}, cards: map[int]*imageCard{}, shown: make(chan struct{}),
	}
	pages.Store(page, s)
	return s
}

func (s *Images) Close() {
	pages.Delete(s.page)
	s.Select(0, nil)
	s.transport.CloseIdleConnections()
}

func (s *Images) remove(id int) {
	c := s.cards[id]
	if c == nil {
		return
	}
	c.cancel()
	for key := range c.keys {
		delete(s.resources, key)
	}
	s.bytes -= c.bytes
	delete(s.cards, id)
}

// Concurrent downloads share the same budget. Check it again before retaining a result.
func (s *Images) remaining(card *imageCard) int {
	return min(maxImage, 16<<20-card.bytes, 48<<20-s.bytes)
}

// Select revokes removed cards before the next asynchronous render begins.
func (s *Images) Select(thread int, allowed map[int]ImageAccess) map[int]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, card := range s.cards {
		access, ok := allowed[id]
		if thread != s.thread || !ok || !access.retains(card.access) {
			s.remove(id)
			continue
		}
		card.access = access
		for target, b := range card.blocked {
			if slices.Contains(access.Hosts, b.tracker.Domain) {
				s.reissue(card, target, b)
			}
		}
	}
	// Preserve identity across header-only patches. Closing then immediately
	// reopening must mint new URLs even when the closed patch was coalesced.
	grants := make(map[int]uint64, len(allowed))
	for id, access := range allowed {
		grant := s.grants[id]
		if thread != s.thread || grant == 0 || !access.retains(s.access[id]) {
			s.serial++
			grant = s.serial
		}
		grants[id] = grant
	}
	s.access = allowed
	s.grants = grants
	if thread != s.thread {
		s.thread = thread
		s.shown = make(chan struct{})
	}
	return grants
}

func (s *Images) Show(thread int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.thread == thread && thread != 0 {
		select {
		case <-s.shown:
		default:
			close(s.shown)
		}
	}
}

func (s *Images) Replace(id int, grant uint64, urls map[string]ImageResource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if grant == 0 || s.grants[id] != grant {
		return
	}
	s.remove(id)
	if len(urls) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	card := &imageCard{
		access: s.access[id], sender: s.access[id].Sender, ctx: ctx, cancel: cancel,
		keys: make(map[string]struct{}, len(urls)), pixels: map[string]bool{}, blocked: map[string]*blockedImage{},
	}
	s.cards[id] = card
	for key, info := range urls {
		if info.HiddenPixel {
			card.pixels[info.URL] = true
		}
		card.keys[key] = struct{}{}
		s.resources[key] = &resource{card: card, url: info.URL}
	}
}

func (s *Images) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "image" {
		http.NotFound(w, r)
		return
	}
	if r.Method != "GET" || r.URL.Host != "localhost" || r.URL.Scheme != imageScheme || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.URL.User != nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	key := strings.TrimPrefix(r.URL.Path, "/")
	item, shown := s.resources[key], s.shown
	s.mu.Unlock()
	if item == nil {
		http.NotFound(w, r)
		return
	}
	card := item.card
	select {
	case <-shown:
	case <-card.ctx.Done():
		return
	case <-r.Context().Done():
		return
	}
	// Concurrent CSS and img references share one request. Cancellation belongs
	// to the card, not the first element (which may disappear during layout).
	item.once.Do(func() {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		case <-card.ctx.Done():
			return
		}
		s.mu.Lock()
		access := card.access
		limit := s.remaining(card)
		s.mu.Unlock()
		if limit <= 0 {
			s.fail(card, key, errBlocked)
			return
		}
		if card.ctx.Err() != nil {
			return
		}
		result, err := download(card.ctx, s.transport, item.url, limit, trackerPolicy{hosts: access.Hosts, allowAll: access.Mode == mc.ImageAll, pixels: card.pixels, exception: item.exception})
		if err != nil {
			if hit, ok := err.(*trackerHit); ok {
				s.block(card, key, hit)
			} else {
				s.fail(card, key, err)
			}
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		n := len(result.data)
		if card.ctx.Err() == nil && n <= s.remaining(card) {
			card.bytes += n
			s.bytes += n
			item.result = result
		} else if card.ctx.Err() == nil {
			s.failLocked(card, key, errBlocked)
		}
	})
	if card.ctx.Err() != nil || item.result.data == nil {
		http.NotFound(w, r)
		return
	}
	if item.result.mime == svgMIME {
		w.Header().Set("Content-Security-Policy", svgPolicy)
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	w.Header().Set("Content-Type", item.result.mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(item.result.data)
}
