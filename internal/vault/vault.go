// Package vault protects one local profile. Only the system keyring holds
// the master key. The on-disk reference authenticates the key before use.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const Directory = "vault-v1"

type Keyring interface {
	Get(string) (string, error)
	Set(string, string) error
	Delete(string) error
}

type Keys struct {
	plain       bool
	createdSlot string
	database    [32]byte
	files       cipher.AEAD
}

// Plain is an explicit user choice. A missing key never enables it.
func Plain() *Keys            { return &Keys{plain: true} }
func (k *Keys) IsPlain() bool { return k != nil && k.plain }

// Ephemeral creates independent keys for disposable stores.
func Ephemeral() *Keys {
	var master [32]byte
	rand.Read(master[:])
	return derive(master[:])
}

func derive(master []byte) *Keys {
	subkey := func(label string) []byte {
		b, err := hkdf.Key(sha256.New, master, nil, "mailvell/v1/"+label, 32)
		if err != nil {
			panic(err)
		}
		return b
	}
	block, err := aes.NewCipher(subkey("files"))
	if err != nil {
		panic(err)
	}
	files, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &Keys{database: [32]byte(subkey("sqlite")), files: files}
}

func (k *Keys) DatabaseKey() string { return hex.EncodeToString(k.database[:]) }

func (k *Keys) Seal(label string, plain []byte) []byte {
	if k.plain {
		return plain
	}
	return k.files.Seal(nil, nil, plain, []byte(label))
}

func (k *Keys) Open(label string, data []byte) ([]byte, error) {
	if k.plain {
		return data, nil
	}
	return k.files.Open(nil, nil, data, []byte(label))
}

func (k *Keys) ReadFile(path string) ([]byte, error) {
	if k == nil {
		return nil, ErrLocked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return k.Open(filepath.Base(path), b)
}

var ErrProvision = errors.New("无法保存本地加密密钥，请解锁或启用系统凭证服务后重试")
var ErrLocked = errors.New("无法解锁 Mailvell 本地数据，请检查系统钥匙串和原始密钥引用，勿删除已有文件")

var ErrReference = fmt.Errorf("密钥引用无效：%w", ErrLocked)
var ErrMismatch = fmt.Errorf("本地密钥校验失败：%w", ErrLocked)

func reference(master, id []byte) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("mailvell/v1/keyref"))
	mac.Write(id)
	return mac.Sum(append([]byte(nil), id...))
}

func keyID(id []byte) string { return "local-v1-" + hex.EncodeToString(id) }

// Unlock never replaces an existing reference or guesses that a failed
// keyring lookup means this is a new profile.
func Unlock(config, cache string, ring Keyring) (*Keys, error) {
	if _, err := os.Lstat(filepath.Join(config, "keyref")); !errors.Is(err, os.ErrNotExist) {
		return UnlockExisting(config, ring)
	}
	for _, dir := range []string{config, cache} {
		entries, e := os.ReadDir(dir)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
		if len(entries) != 0 {
			return nil, ErrReference
		}
	}
	return Create(config, ring)
}

// UnlockExisting never provisions a key, even if both directories are empty.
func UnlockExisting(config string, ring Keyring) (*Keys, error) {
	path := filepath.Join(config, "keyref")
	ref, err := os.ReadFile(path)
	if err == nil {
		if len(ref) != 16+sha256.Size {
			return nil, ErrReference
		}
		id := ref[:16]
		value, err := ring.Get(keyID(id))
		if err != nil {
			return nil, ErrLocked
		}
		master, err := hex.DecodeString(value)
		if err != nil || len(master) != 32 || !hmac.Equal(ref, reference(master, id)) {
			return nil, ErrMismatch
		}
		return derive(master), nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrReference
	}
	return nil, err
}

// Create provisions a brand new key slot without replacing a key reference.
// The caller owns the empty destination or a marked migration workspace.
func Create(config string, ring Keyring) (*Keys, error) {
	path := filepath.Join(config, "keyref")
	if err := os.MkdirAll(config, 0700); err != nil {
		return nil, err
	}
	id, master := make([]byte, 16), make([]byte, 32)
	rand.Read(id)
	rand.Read(master)
	name, value := keyID(id), hex.EncodeToString(master)
	// Concurrent first starts use distinct slots. Only the process winning
	// exclusive publication keeps its new key.
	if err := ring.Set(name, value); err != nil {
		_ = ring.Delete(name)
		return nil, ErrProvision
	}
	keep := false
	defer func() {
		if !keep {
			_ = ring.Delete(name)
		}
	}()
	if got, e := ring.Get(name); e != nil || got != value {
		return nil, ErrProvision
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(reference(master, id)); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	keep = true
	keys := derive(master)
	keys.createdSlot = name
	return keys, nil
}

// DiscardNewKey rolls back an unpublished destination only. Reopened and
// plaintext stores have no newly provisioned slot.
func (k *Keys) DiscardNewKey(ring Keyring) error {
	if k == nil || k.createdSlot == "" {
		return nil
	}
	return ring.Delete(k.createdSlot)
}

// WriteFile replaces a file atomically after applying the selected storage mode.
func (k *Keys) WriteFile(path string, data []byte) error {
	if k == nil {
		return ErrLocked
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".sealed-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(k.Seal(filepath.Base(path), data)); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
