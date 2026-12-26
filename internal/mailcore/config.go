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
	if _, err := net.LookupPort("tcp", e.Port); err != nil {
		return fmt.Errorf("invalid port: %w", err)
	}
	return nil
}

type Account struct {
	ID, Name, Email string
	Incoming        Endpoint
}
type Identity struct {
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
}
type Keyring struct{}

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
func (s Store) AddAccount(c Config, a Account, secret string) (Config, error) {
	if err := validateEmail(a.Email); err != nil {
		return c, err
	}
	if err := a.Incoming.Validate(); err != nil {
		return c, err
	}
	if secret == "" {
		return c, errors.New("password or app authorization code required")
	}
	a.ID = NewID()
	if a.Name == "" {
		a.Name = a.Email
	}
	if err := s.Secrets.Set(AccountSecret(a.ID), secret); err != nil {
		return c, err
	}
	c.Accounts = append(append([]Account(nil), c.Accounts...), a)
	return c, s.Save(c)
}
func (s Store) AddIdentity(c Config, i Identity, secret string) (Config, error) {
	if err := validateEmail(i.Email); err != nil {
		return c, err
	}
	if err := i.Outgoing.Validate(); err != nil {
		return c, err
	}
	if secret == "" {
		return c, errors.New("SMTP password required")
	}
	found := false
	for _, a := range c.Accounts {
		if a.ID == i.AccountID {
			found = true
		}
	}
	if !found {
		return c, errors.New("choose an existing mailbox")
	}
	i.ID = NewID()
	if err := s.Secrets.Set(IdentitySecret(i.ID), secret); err != nil {
		return c, err
	}
	c.Identities = append(append([]Identity(nil), c.Identities...), i)
	return c, s.Save(c)
}
