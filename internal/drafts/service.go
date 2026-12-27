package drafts

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// DefaultDebounce is the fallback autosave delay from Email defaults.
const DefaultDebounce = time.Duration(mc.DefaultDraftDebounceMilliseconds) * time.Millisecond

// Backend is the persistence port used by the draft worker. The application
// may replace the functions dynamically, for example while the local cache is
// unavailable or during tests.
type Backend struct {
	Save   func(context.Context, mailcache.Draft) (mailcache.Draft, error)
	Delete func(context.Context, string) error
	Load   func(context.Context, string) ([]mailcache.Draft, error)
}

type draftJob struct {
	isDelete   bool
	draft      mailcache.Draft
	deleteID   string
	savedDone  func(mailcache.Draft, error)
	deleteDone func(error)
}

// Service owns one serial worker for local draft saves and deletes. Saves and
// deletes execute in submission order, so a late save can never resurrect a
// draft after a queued delete.
type Service struct {
	backend  Backend
	debounce func() time.Duration

	mu       sync.Mutex
	queue    []draftJob
	closed   bool
	stopOnce sync.Once
	wake     chan struct{}
	done     chan struct{}
}

func NewService(backend Backend, debounce func() time.Duration) *Service {
	s := &Service{
		backend: backend, debounce: debounce,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	go s.run()
	return s
}

func (s *Service) run() {
	defer close(s.done)
	for {
		<-s.wake
		for {
			s.mu.Lock()
			if len(s.queue) == 0 {
				closed := s.closed
				s.mu.Unlock()
				if closed {
					return
				}
				break
			}
			job := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if job.isDelete {
				var err error
				if s.backend.Delete == nil {
					err = errors.New("本地草稿存储不可用")
				} else {
					err = s.backend.Delete(ctx, job.deleteID)
				}
				cancel()
				if job.deleteDone != nil {
					job.deleteDone(err)
				}
				continue
			}
			var saved mailcache.Draft
			var err error
			if s.backend.Save == nil {
				err = errors.New("本地草稿存储不可用")
			} else {
				saved, err = s.backend.Save(ctx, job.draft)
			}
			cancel()
			if job.savedDone != nil {
				job.savedDone(saved, err)
			}
		}
	}
}

func (s *Service) enqueue(job draftJob) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.queue = append(s.queue, job)
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return true
}

func (s *Service) save(d mailcache.Draft, done func(mailcache.Draft, error)) bool {
	return s.enqueue(draftJob{draft: d, savedDone: done})
}

func (s *Service) delete(id string, done func(error)) bool {
	return s.enqueue(draftJob{isDelete: true, deleteID: id, deleteDone: done})
}

// List reads saved drafts without blocking or reordering the write worker.
func (s *Service) List(ctx context.Context, after string) ([]mailcache.Draft, error) {
	if s.backend.Load == nil {
		return nil, errors.New("本地草稿存储不可用")
	}
	return s.backend.Load(ctx, after)
}

// Debounce returns the current configured autosave delay.
func (s *Service) Debounce() time.Duration {
	if s.debounce == nil {
		return DefaultDebounce
	}
	if d := s.debounce(); d > 0 {
		return d
	}
	return DefaultDebounce
}

// Stop flushes still-open editors, rejects further jobs, and waits for every
// already queued write to finish. The callback runs once, before closure.
func (s *Service) Stop(flush func()) {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		if flush != nil {
			flush()
		}
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		select {
		case s.wake <- struct{}{}:
		default:
		}
		<-s.done
	})
}

// Closed reports whether Stop has begun rejecting new jobs.
func (s *Service) Closed() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}
