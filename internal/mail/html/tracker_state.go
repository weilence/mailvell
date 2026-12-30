package mailhtml

import (
	"crypto/rand"
	"errors"
	"net"
	"slices"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

// The UI receives display text and opaque identifiers only. Keep original and
// redirect URLs in the reader's ephemeral image session.
type Tracker struct {
	ID             int
	Domain, Reason string
	Sender         string `json:",omitempty"`
	Purpose        string `json:",omitempty"`
	Documentation  string `json:"-"`
}

type TrackerUpdate struct {
	Remote, Sender bool
	Card           int
	Blocked        []Tracker
	Failed         int
	Failure        string
	Retry          map[string]string `json:",omitempty"`
}

type trackerHit struct {
	target, domain, reason string
}

func (*trackerHit) Error() string { return "suspected email tracker" }

type blockedImage struct {
	tracker Tracker
	keys    []string
}

func (s *Images) notify(card *imageCard) {
	card.changed = true
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *Images) block(card *imageCard, key string, hit *trackerHit) {
	info := matchPurpose(bundledPurposes(), card.sender, hit.target)
	s.mu.Lock()
	defer s.mu.Unlock()
	if card.ctx.Err() != nil {
		return
	}
	b := card.blocked[hit.target]
	if b == nil {
		s.nextTracker++
		t := Tracker{ID: s.nextTracker, Domain: hit.domain, Reason: hit.reason, Purpose: info.Description, Documentation: info.Documentation}
		if mc.ValidTrackerHost(hit.domain) {
			t.Sender = card.sender
		}
		b = &blockedImage{tracker: t}
		card.blocked[hit.target] = b
	}
	b.keys = append(b.keys, key)
	if slices.Contains(card.access.Hosts, hit.domain) {
		s.reissue(card, hit.target, b)
		return
	}
	s.notify(card)
}

// Only expose fixed messages. Transport errors may contain private URLs.
func (s *Images) fail(card *imageCard, key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if card.ctx.Err() == nil {
		s.failLocked(card, key, err)
	}
}

func (s *Images) failLocked(card *imageCard, key string, err error) {
	reason := "请检查网络或代理设置"
	var dns *net.DNSError
	if errors.As(err, &dns) {
		reason = "域名解析失败，请检查网络或 DNS 设置"
	} else if errors.Is(err, errBlocked) {
		reason = "地址、响应或图片不符合加载要求"
	}
	if card.failed == nil {
		card.failed = map[string]string{}
	}
	card.failed[key] = reason
	s.notify(card)
}

// RetryFailed renews only failed references. Apply the full policy again.
func (s *Images) RetryFailed(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	card := s.cards[id]
	if card == nil || len(card.failed) == 0 {
		return
	}
	for key := range card.failed {
		s.replaceKeys(card, &resource{card: card, url: s.resources[key].url}, []string{key})
	}
	card.failed = nil
	s.notify(card)
}

// Resolve page commands from a live hit, never from a page-provided URL.
func (s *Images) TrackerFor(id, trackerID int) (Tracker, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if card := s.cards[id]; card != nil {
		for _, b := range card.blocked {
			if b.tracker.ID == trackerID {
				return b.tracker, true
			}
		}
	}
	return Tracker{}, false
}

// AllowTracker only reissues the selected image. Reusing the original
// element URL could display a cached failure. No other images are reloaded.
func (s *Images) AllowTracker(id, trackerID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	card := s.cards[id]
	if card == nil {
		return
	}
	for target, b := range card.blocked {
		if b.tracker.ID != trackerID {
			continue
		}
		s.reissue(card, target, b)
		return
	}
}

func (s *Images) reissue(card *imageCard, target string, b *blockedImage) {
	delete(card.blocked, target)
	s.replaceKeys(card, &resource{card: card, url: target, exception: target}, b.keys)
	s.notify(card)
}

func (s *Images) replaceKeys(card *imageCard, item *resource, keys []string) {
	newKey := rand.Text()
	s.resources[newKey] = item
	card.keys[newKey] = struct{}{}
	if card.retry == nil {
		card.retry = map[string]string{}
	}
	for _, key := range keys {
		delete(card.keys, key)
		delete(s.resources, key)
		card.retry[ImageOrigin()+"/"+key] = ImageOrigin() + "/" + newKey
	}
}

func (s *Images) Changes() <-chan struct{} { return s.changes }

// Drain changes alongside normal reader patches on the single page writer.
func (s *Images) TrackerUpdates() []TrackerUpdate {
	s.mu.Lock()
	defer s.mu.Unlock()
	var updates []TrackerUpdate
	for id, card := range s.cards {
		if !card.changed {
			continue
		}
		if len(card.retry) > 0 && card.styles > 0 {
			s.retryStyles(card)
		}
		u := TrackerUpdate{Remote: card.remote, Sender: card.sender != "", Card: id, Retry: card.retry, Failed: len(card.failed)}
		for _, reason := range card.failed {
			if u.Failure != "" && u.Failure != reason {
				u.Failure = "部分图片无法连接或不符合加载要求"
				break
			}
			u.Failure = reason
		}
		for _, b := range card.blocked {
			u.Blocked = append(u.Blocked, b.tracker)
		}
		slices.SortFunc(u.Blocked, func(a, b Tracker) int { return a.ID - b.ID })
		updates = append(updates, u)
		card.changed = false
		card.retry = nil
	}
	return updates
}
