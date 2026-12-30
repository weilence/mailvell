package mailhtml

import (
	"context"
	"net/http"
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
	card   *imageCard
	url    string
	once   sync.Once
	result imageData
}

type imageCard struct {
	ctx    context.Context
	cancel context.CancelFunc
	bytes  int
	keys   []string
}

// Images owns one ephemeral reader's grants and connection pool.
type Images struct {
	mu        sync.Mutex
	page      *mygo.Page
	transport *http.Transport
	slots     chan struct{}
	thread    int
	serial    uint64
	grants    map[int]uint64
	shown     chan struct{}
	resources map[string]*resource
	cards     map[int]*imageCard
	bytes     int
}

func NewImages(page *mygo.Page, p mc.ImageProxySettings) *Images {
	s := &Images{
		page: page, transport: imageTransport(p), slots: make(chan struct{}, 6),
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
	for _, key := range c.keys {
		delete(s.resources, key)
	}
	s.bytes -= c.bytes
	delete(s.cards, id)
}

// Select revokes removed cards before the next asynchronous render begins.
func (s *Images) Select(thread int, allowed map[int]bool) map[int]uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.cards {
		if thread != s.thread || !allowed[id] {
			s.remove(id)
		}
	}
	// Preserve identity across header-only patches. Closing then immediately
	// reopening must mint new URLs even when the closed patch was coalesced.
	grants := make(map[int]uint64, len(allowed))
	for id, ok := range allowed {
		if !ok {
			continue
		}
		grant := s.grants[id]
		if thread != s.thread || grant == 0 {
			s.serial++
			grant = s.serial
		}
		grants[id] = grant
	}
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

func (s *Images) Replace(id int, grant uint64, urls map[string]string) {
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
	card := &imageCard{ctx: ctx, cancel: cancel}
	s.cards[id] = card
	for key, raw := range urls {
		card.keys = append(card.keys, key)
		s.resources[key] = &resource{card: card, url: raw}
	}
}

func (s *Images) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" || r.URL.Host != "localhost" || r.URL.Scheme != imageScheme || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.URL.User != nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	item, shown := s.resources[strings.TrimPrefix(r.URL.Path, "/")], s.shown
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
		full := card.bytes >= 16<<20 || s.bytes >= 48<<20
		s.mu.Unlock()
		if full || card.ctx.Err() != nil {
			return
		}
		result, err := download(card.ctx, s.transport, item.url)
		if err != nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		n := len(result.data)
		if card.ctx.Err() == nil && card.bytes+n <= 16<<20 && s.bytes+n <= 48<<20 {
			card.bytes += n
			s.bytes += n
			item.result = result
		}
	})
	if card.ctx.Err() != nil || item.result.data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", item.result.mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(item.result.data)
}
