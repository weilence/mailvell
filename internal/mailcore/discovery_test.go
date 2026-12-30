package mailcore

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/roaming"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

type sharedRing struct {
	testutil.Secrets
	reject     string
	denyShared string
}

func (r *sharedRing) MailboxKeys() ([]string, error) {
	return slices.Collect(maps.Keys(r.Secrets)), nil
}

func (r *sharedRing) Set(k, v string) error {
	if r.denyShared == v && shared(k) {
		return roaming.ErrUnavailable
	}
	if v == r.reject {
		return errors.New("synthetic failure")
	}
	return r.Secrets.Set(k, v)
}

func device(t *testing.T, r *sharedRing) Store {
	return Store{Keys: vault.Ephemeral(), Secrets: r, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
}

func sampleBox() account.Account {
	p, _ := account.LookupPreset("synthetic@163.com")
	return account.Account{Name: "测试", Email: p.Incoming.Username, Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: p.ServerSaves}
}

func TestDiscoveryAcrossDevices(t *testing.T) {
	r := &sharedRing{Secrets: testutil.Secrets{}, reject: "bad"}
	first, second := device(t, r), device(t, r)
	cfg, err := first.PutAccount(Config{}, sampleBox(), "in", "out")
	if err != nil {
		t.Fatal(err)
	}
	items, err := second.Discover(Config{})
	if err != nil || len(items) != 1 || items[0].Name != "" {
		t.Fatal(err)
	}
	a := items[0]
	checked := 0
	verify := func(_ context.Context, p account.Preset, in, out string) error {
		checked++
		if p.Incoming != a.Incoming || p.Outgoing != a.Outgoing || in != "in" || out != "out" {
			t.Fatal("wrong credential binding")
		}
		return nil
	}
	forged := a
	forged.Outgoing.Host = "wrong.invalid"
	if _, err = second.Restore(t.Context(), Config{}, forged, verify); err == nil || checked != 0 {
		t.Fatal("accepted changed target")
	}
	local, err := second.Restore(t.Context(), Config{}, a, verify)
	if err != nil || checked != 1 || len(r.Secrets) != 2 {
		t.Fatal(err)
	}
	if items, _ = second.Discover(local); len(items) != 0 {
		t.Fatal("duplicate")
	}
	old := maps.Clone(r.Secrets)
	if _, err = first.PutAccount(cfg, cfg.Accounts[0], "new", "bad"); err == nil || !maps.Equal(old, r.Secrets) {
		t.Fatal("failed rollback")
	}
	cfg, err = first.PutAccount(cfg, cfg.Accounts[0], "changed", "")
	if err != nil || r.Secrets[local.Accounts[0].SecretKey()] != "changed" || len(r.Secrets) != 2 {
		t.Fatal("lost shared reference", err)
	}
	local, err = second.DeleteAccount(local, local.Accounts[0].ID)
	if err != nil || len(r.Secrets) != 2 {
		t.Fatal("local removal erased shared credentials")
	}
	if items, _ = second.Discover(local); len(items) != 1 {
		t.Fatal("cannot recover removed account")
	}
	_, err = first.RemoveAccount(cfg, cfg.Accounts[0].ID, true)
	if err != nil || len(r.Secrets) != 0 {
		t.Fatal("shared deletion failed")
	}
}

func TestDiscoveryPartialAndPlain(t *testing.T) {
	r := &sharedRing{Secrets: testutil.Secrets{"imap:r1-invalid": "ignored"}}
	s := device(t, r)
	cfg, err := s.PutAccount(Config{}, sampleBox(), "in", "out")
	if err != nil {
		t.Fatal(err)
	}
	delete(r.Secrets, cfg.Accounts[0].DefaultSender().SecretKey())
	if items, err := s.Discover(Config{}); err != nil || len(items) != 0 {
		t.Fatal("partial pair exposed")
	}
	s.Keys = vault.Plain()
	if _, err := s.Discover(Config{}); err == nil {
		t.Fatal("plain discovery enabled")
	}
}

func TestUnavailableRoamingWriteUsesLocalKeyring(t *testing.T) {
	for _, deny := range []string{"in", "out"} {
		t.Run(deny, func(t *testing.T) {
			r := &sharedRing{Secrets: testutil.Secrets{}, denyShared: deny}
			s := device(t, r)
			cfg, err := s.PutAccount(Config{}, sampleBox(), "in", "out")
			if err != nil {
				t.Fatal(err)
			}
			saved, err := s.Load()
			if err != nil || len(saved.Accounts) != 1 {
				t.Fatal("missing saved account", err)
			}
			a := saved.Accounts[0]
			if Discoverable(a) || len(r.Secrets) != 2 || r.Secrets[a.SecretKey()] != "in" || r.Secrets[a.DefaultSender().SecretKey()] != "out" {
				t.Fatal("expected only two local entries")
			}
			if _, err = s.DeleteAccount(cfg, a.ID); err != nil || len(r.Secrets) != 0 {
				t.Fatal("local cleanup failed", err)
			}
		})
	}
}
func TestExistingSharedAccountDoesNotSilentlyDetach(t *testing.T) {
	r := &sharedRing{Secrets: testutil.Secrets{}}
	s := device(t, r)
	cfg, err := s.PutAccount(Config{}, sampleBox(), "in", "out")
	if err != nil {
		t.Fatal(err)
	}
	old := maps.Clone(r.Secrets)
	r.denyShared = "new-out"
	if _, err = s.PutAccount(cfg, cfg.Accounts[0], "new-in", "new-out"); !errors.Is(err, roaming.ErrUnavailable) || !maps.Equal(old, r.Secrets) {
		t.Fatal("changed shared credentials", err)
	}
}
