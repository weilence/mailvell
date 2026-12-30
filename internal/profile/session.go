package profile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"github.com/weilence/mailvell/internal/vault"
)

var (
	ErrBusy          = errors.New("本地存储正被占用，请稍后重试")
	ErrPending       = errors.New("请在桌面应用中完成本地存储切换")
	ErrUninitialized = errors.New("请先在桌面应用中初始化本地数据")
)

// Lock files live outside the directories replaced by a migration.
func (p Profile) lock(name string) *flock.Flock {
	return flock.New(filepath.Join(filepath.Dir(p.Config), name))
}

func (p Profile) DesktopLock() *flock.Flock { return p.lock("desktop.lock") }

func (p Profile) Exclusive(ctx context.Context) (*flock.Flock, error) {
	lock := p.lock("storage.lock")
	ok, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) || (err == nil && !ok) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, err
	}
	return lock, nil
}

// Session pins the active mode. Callers must close all database connections
// and finish file operations before closing the session.
type Session struct {
	Profile
	Keys *vault.Keys
	lock *flock.Flock
}

func (s *Session) Close() error { return s.lock.Unlock() }

// OpenExisting never initializes a profile, clears a pending request or
// resumes cleanup. Only the desktop can do that under an exclusive lock.
func (p Profile) OpenExisting() (*Session, error) {
	if _, err := os.Stat(filepath.Dir(p.Config)); errors.Is(err, os.ErrNotExist) {
		return nil, ErrUninitialized
	} else if err != nil {
		return nil, err
	}
	lock := p.lock("storage.lock")
	ok, err := lock.TryRLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBusy
	}
	s, err := p.openLocked()
	if err != nil {
		lock.Unlock()
		return nil, err
	}
	s.lock = lock
	return s, nil
}

func (p Profile) openLocked() (*Session, error) {
	active, err := p.Active()
	if err != nil {
		return nil, err
	}
	if active.Empty() {
		return nil, ErrUninitialized
	}
	keys := vault.Plain()
	if !active.Plain() {
		keys, err = vault.UnlockExisting(active.Config, active.Ring)
		if err != nil {
			return nil, err
		}
	}
	id, err := active.Pending(keys)
	if err != nil {
		return nil, err
	}
	if id != "" {
		return nil, ErrPending
	}
	if _, err = os.Lstat(filepath.Join(active.Config, "retire")); err == nil {
		return nil, ErrPending
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &Session{Profile: active, Keys: keys}, nil
}
