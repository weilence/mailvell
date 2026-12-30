package profile

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func fixture(t *testing.T) Profile {
	dir := t.TempDir()
	return Profile{filepath.Join(dir, vault.Directory), filepath.Join(dir, "cache", vault.Directory), testutil.Secrets{}}
}

func TestExistingOnly(t *testing.T) {
	p := fixture(t)
	if _, err := p.OpenExisting(); !errors.Is(err, ErrUninitialized) {
		t.Fatal(err)
	}
	if !p.Empty() || len(p.Ring.(testutil.Secrets)) != 0 {
		t.Fatal("provisioned empty profile")
	}
	if err := os.MkdirAll(p.Config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Config, "mailboxes.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.OpenExisting(); !errors.Is(err, vault.ErrReference) {
		t.Fatal(err)
	}
	if len(p.Ring.(testutil.Secrets)) != 0 {
		t.Fatal("replaced missing key")
	}
}

func TestPendingBlocksExisting(t *testing.T) {
	for _, plain := range []bool{true, false} {
		p := fixture(t)
		active := p
		if plain {
			p.Ring = nil
			active = p.Other()
			if err := active.SelectMode(); err != nil {
				t.Fatal(err)
			}
		}
		keys, err := active.Keys()
		if err != nil {
			t.Fatal(err)
		}
		if err = active.Store(keys).Save(mailcore.Config{}); err != nil {
			t.Fatal(err)
		}
		s, err := p.OpenExisting()
		if err != nil {
			t.Fatal(err)
		}
		if s.Keys.IsPlain() != plain {
			t.Fatal("incorrect mode")
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		if err = active.Request(keys); err != nil {
			t.Fatal(err)
		}
		if _, err = p.OpenExisting(); !errors.Is(err, ErrPending) {
			t.Fatal(err)
		}
		id, err := active.Pending(keys)
		if err != nil || id == "" {
			t.Fatal("request lost", err)
		}
		if err = active.Cancel(id); err != nil {
			t.Fatal(err)
		}
		if err = keys.WriteFile(filepath.Join(active.Config, "retire"), []byte(id)); err != nil {
			t.Fatal(err)
		}
		if _, err = p.OpenExisting(); !errors.Is(err, ErrPending) {
			t.Fatal(err)
		}
	}
}

// The child exits without unlocking. The OS must release its shared lock.
func TestStorageLockProcesses(t *testing.T) {
	if root := os.Getenv("MAILVELL_TEST_SHARED_ROOT"); root != "" {
		p := Profile{Config: filepath.Join(root, vault.Directory), Cache: filepath.Join(root, "cache", vault.Directory)}
		if _, err := p.OpenExisting(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := p.Exclusive(ctx); !errors.Is(err, ErrBusy) {
			t.Fatal(err)
		}
		return
	}
	p := fixture(t)
	if err := p.Other().SelectMode(); err != nil {
		t.Fatal(err)
	}
	if err := p.Other().Store(vault.Plain()).Save(mailcore.Config{}); err != nil {
		t.Fatal(err)
	}
	s, err := p.OpenExisting()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStorageLockProcesses$")
	cmd.Env = append(os.Environ(), "MAILVELL_TEST_SHARED_ROOT="+filepath.Dir(p.Config))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	lock, err := p.Exclusive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Unlock()
	if _, err = p.OpenExisting(); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}
