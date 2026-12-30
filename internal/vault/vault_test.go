package vault_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestKeyringRestartAndLoss(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	ring := testutil.Secrets{}
	k, err := vault.Unlock(dir, cache, ring)
	if err != nil || len(ring) != 1 {
		t.Fatal("initialization", err)
	}
	var id, secret string
	for id, secret = range ring {
	}
	ref := filepath.Join(dir, "keyref")
	b, err := os.ReadFile(ref)
	master, e := hex.DecodeString(secret)
	if err != nil || e != nil || len(master) != 32 || bytes.Contains(b, master) || bytes.Contains(b, []byte(secret)) {
		t.Fatal("invalid key reference")
	}
	path := filepath.Join(dir, "session.json")
	plain := []byte("synthetic-sensitive-folder")
	if err = k.WriteFile(path, plain); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, plain) {
		t.Fatal("unprotected session")
	}
	if _, err = k.Open("mailboxes.json", data); err == nil {
		t.Fatal("file substitution accepted")
	}
	data[len(data)-1] ^= 1
	if _, err = k.Open("session.json", data); err == nil {
		t.Fatal("modified ciphertext accepted")
	}
	for _, wrong := range []string{"", "broken", strings.Repeat("0", 64)} {
		ring[id] = wrong
		if _, err = vault.Unlock(dir, cache, ring); !errors.Is(err, vault.ErrLocked) || len(ring) != 1 || ring[id] != wrong {
			t.Fatal("lost key replaced", err)
		}
	}
	ring[id] = secret
	reopened, err := vault.Unlock(dir, cache, ring)
	if err != nil || reopened.DatabaseKey() != k.DatabaseKey() {
		t.Fatal("unstable database key", err)
	}
	if got, err := reopened.ReadFile(path); err != nil || !bytes.Equal(got, plain) {
		t.Fatal("cannot reopen", err)
	}
	if err = os.Remove(ref); err != nil {
		t.Fatal(err)
	}
	if _, err = vault.Unlock(dir, cache, ring); !errors.Is(err, vault.ErrLocked) || len(ring) != 1 {
		t.Fatal("missing reference replaced")
	}
	if _, err = vault.Unlock(t.TempDir(), dir, ring); !errors.Is(err, vault.ErrLocked) || len(ring) != 1 {
		t.Fatal("existing cache ignored")
	}
}

type failingRing struct {
	testutil.Secrets
	failWrite bool
}

func (r failingRing) Set(id, value string) error {
	r.Secrets[id] = value
	if r.failWrite {
		return errors.New("write failed")
	}
	return nil
}
func (r failingRing) Get(string) (string, error) { return "", errors.New("read failed") }

func TestFailedProvisioningRollsBack(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		dir := t.TempDir()
		ring := failingRing{testutil.Secrets{}, failWrite}
		if _, err := vault.Unlock(dir, t.TempDir(), ring); err == nil || len(ring.Secrets) != 0 {
			t.Fatal("new key retained")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("failed initialization published data")
		}
	}
}
