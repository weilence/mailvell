package mailcore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/zalando/go-keyring"
)

const service = "mailvell"

type Endpoint struct {
	Host     string
	Port     string
	Username string
	Security string // TLS or STARTTLS; plaintext is deliberately unsupported.
}

func (e Endpoint) Address() string { return net.JoinHostPort(e.Host, e.Port) }
func (e Endpoint) Validate() error {
	if strings.TrimSpace(e.Host) == "" || strings.TrimSpace(e.Port) == "" || strings.TrimSpace(e.Username) == "" {
		return errors.New("server, port and username are required")
	}
	if e.Security != "TLS" && e.Security != "STARTTLS" {
		return errors.New("TLS or STARTTLS is required")
	}
	if p, err := strconv.ParseUint(e.Port, 10, 16); err != nil || p == 0 {
		return fmt.Errorf("invalid port: %q", e.Port)
	}
	return nil
}

type Account struct {
	Credential      string
	ID, Name, Email string
	Incoming        Endpoint
}

type Identity struct {
	Credential                 string
	SentFolder                 string
	ServerSaves                bool
	ID, AccountID, Name, Email string
	Outgoing                   Endpoint
}

type Config struct {
	Accounts   []Account
	Identities []Identity
}

type SecretStore interface {
	Get(string) (string, error)
	Set(string, string) error
	Delete(string) error
}

type Keyring struct{}

func (Keyring) Delete(id string) error        { return keyring.Delete(service, id) }
func (Keyring) Get(id string) (string, error) { return keyring.Get(service, id) }
func (Keyring) Set(id, secret string) error   { return keyring.Set(service, id, secret) }
func AccountSecret(id string) string          { return "imap:" + id }
func IdentitySecret(id string) string         { return "smtp:" + id }
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type Store struct {
	Path    string
	Secrets SecretStore
}

func DefaultStore() (Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(dir, service, "accounts.json"), Keyring{}}, nil
}

func (s Store) Load() (Config, error) {
	var c Config
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}

func (s Store) Save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".accounts-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}

func validateEmail(email string) error {
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email {
		return errors.New("enter one email address without a display name")
	}
	return nil
}

func (a Account) secretKey() string {
	if a.Credential != "" {
		return AccountSecret(a.Credential)
	}
	return AccountSecret(a.ID)
}

func (i Identity) secretKey() string {
	if i.Credential != "" {
		return IdentitySecret(i.Credential)
	}
	return IdentitySecret(i.ID)
}

// Rotate into a fresh key before committing. The previous config and
// credential stay usable until the atomic file replacement succeeds.
func (s Store) commit(before, next Config, key, old, secret string) (Config, error) {
	if err := s.Secrets.Set(key, secret); err != nil {
		return before, err
	}
	if err := s.Save(next); err != nil {
		return before, errors.Join(err, s.Secrets.Delete(key))
	}
	if old != "" {
		if err := s.Secrets.Delete(old); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return next, &CleanupError{err}
		}
	}
	return next, nil
}

type CleanupError struct{ Err error }

func (e *CleanupError) Error() string {
	return "配置已保存，旧凭证清理失败: " + e.Err.Error()
}

func (s Store) AddAccount(c Config, a Account, secret string) (Config, error) {
	a.ID = ""
	return s.PutAccount(c, a, secret)
}

func (s Store) PutAccount(c Config, a Account, secret string) (Config, error) {
	if err := validateEmail(a.Email); err != nil {
		return c, err
	}
	if err := a.Incoming.Validate(); err != nil {
		return c, err
	}
	if secret == "" {
		return c, errors.New("请填写密码或授权码")
	}
	if a.Name == "" {
		a.Name = a.Email
	}
	next := c
	next.Accounts = slices.Clone(c.Accounts)
	old := ""
	if a.ID == "" {
		a.ID = NewID()
		a.Credential = ""
		next.Accounts = append(next.Accounts, a)
	} else {
		j := slices.IndexFunc(c.Accounts, func(v Account) bool { return a.ID == v.ID })
		if j < 0 {
			return c, errors.New("unknown mailbox")
		}
		old = c.Accounts[j].secretKey()
		a.Credential = NewID()
		next.Accounts[j] = a
	}
	return s.commit(c, next, a.secretKey(), old, secret)
}

func (s Store) AddIdentity(c Config, i Identity, secret string) (Config, error) {
	i.ID = ""
	return s.PutIdentity(c, i, secret)
}

func (s Store) PutIdentity(c Config, i Identity, secret string) (Config, error) {
	if err := validateEmail(i.Email); err != nil {
		return c, err
	}
	if err := i.Outgoing.Validate(); err != nil {
		return c, err
	}
	if secret == "" {
		return c, errors.New("请填写 SMTP 密码或授权码")
	}
	if !slices.ContainsFunc(c.Accounts, func(a Account) bool { return i.AccountID == a.ID }) {
		return c, errors.New("choose an existing mailbox")
	}
	next := c
	next.Identities = slices.Clone(c.Identities)
	old := ""
	if i.ID == "" {
		i.ID = NewID()
		i.Credential = ""
		next.Identities = append(next.Identities, i)
	} else {
		j := slices.IndexFunc(c.Identities, func(v Identity) bool { return i.ID == v.ID && i.AccountID == v.AccountID })
		if j < 0 {
			return c, errors.New("unknown identity")
		}
		old = c.Identities[j].secretKey()
		i.Credential = NewID()
		next.Identities[j] = i
	}
	return s.commit(c, next, i.secretKey(), old, secret)
}
