package mailhtml

import (
	"context"
	"net/http"
	"time"
)

// Share a single authorized HTTP hop only. Each card checks the next
// Location and decides independently whether it may follow it.
type hopKey struct {
	scope, url, etag, modified string
	kind                       resourceKind
	limit                      int
}
type hopResult struct {
	status         int
	header         http.Header
	data           []byte
	sent, received time.Time
}
type flight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	result  hopResult
	err     error
}

func (s *Images) fetch(ctx context.Context, req *http.Request, key hopKey) (hopResult, error) {
	if key.scope == "" {
		return s.transfer(ctx, req, key.limit)
	}
	s.mu.Lock()
	if s.flights == nil {
		s.flights = make(map[hopKey]*flight)
	}
	f := s.flights[key]
	if f == nil {
		shared, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		f = &flight{done: make(chan struct{}), cancel: cancel}
		s.flights[key] = f
		go func() {
			defer cancel()
			f.result, f.err = s.transfer(shared, req, key.limit)
			s.mu.Lock()
			if s.flights[key] == f {
				delete(s.flights, key)
			}
			close(f.done)
			s.mu.Unlock()
		}()
	}
	f.waiters++
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.result, f.err
	case <-ctx.Done():
		s.mu.Lock()
		f.waiters--
		if f.waiters == 0 {
			f.cancel()
			if s.flights[key] == f {
				delete(s.flights, key)
			}
		}
		s.mu.Unlock()
		return hopResult{}, ctx.Err()
	}
}

func (s *Images) transfer(ctx context.Context, req *http.Request, limit int) (hopResult, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return hopResult{}, ctx.Err()
	}
	req = req.WithContext(context.WithValue(ctx, dialKey{}, dialRequest{req.URL.Scheme, ctx}))
	res := hopResult{sent: time.Now()}
	resp, err := s.transport.RoundTrip(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	res.status, res.header, res.received = resp.StatusCode, resp.Header, time.Now()
	if res.status == 200 {
		res.data, err = readResourceBody(resp, limit)
	}
	return res, err
}
