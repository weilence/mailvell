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
	ID, Name, Email                string
	Incoming, Outgoing             Endpoint
	IMAPCredential, SMTPCredential string
	SentFolder                     string
	ServerSaves                    bool
	// OfflineDays is the automatic background prefetch window in days.
	// A nil value uses DefaultOfflineDays; an explicit 0 disables automatic
	// prefetch. Opening a message still caches its body on demand.
	OfflineDays *int `json:"OfflineDays,omitempty"`
	// CacheLimit is the per-account body cache budget in bytes. Zero uses
	// DefaultCacheLimit.
	CacheLimit int64 `json:"CacheLimit,omitempty"`
}

const (
	// DefaultOfflineDays is the background prefetch window used when an
	// account configuration has no explicit value.
	DefaultOfflineDays = 90
	// DefaultCacheLimit is the body cache budget in bytes used when an
	// account has no explicit limit.
	DefaultCacheLimit = int64(5 << 30)
)

var (
	offlineDayOptions = []int{0, 7, 30, 90, 180, 365}
	cacheLimitOptions = []int64{64 << 20, 512 << 20, 1 << 30, 2 << 30, 5 << 30, 10 << 30}
)

// OfflineOptions returns the supported automatic offline windows in days.
// Zero disables background prefetch.
func OfflineOptions() []int { return slices.Clone(offlineDayOptions) }

// CacheLimitOptions returns the supported per-account body cache budgets in
// bytes.
func CacheLimitOptions() []int64 { return slices.Clone(cacheLimitOptions) }

// ValidOfflineDays reports whether days is one of the supported automatic
// offline windows. Zero means disabled.
func ValidOfflineDays(days int) bool { return slices.Contains(offlineDayOptions, days) }

// ValidCacheLimit reports whether limit is one of the supported per-account
// body cache budgets.
func ValidCacheLimit(limit int64) bool { return slices.Contains(cacheLimitOptions, limit) }

// OfflineWindow returns the effective automatic offline window in days.
// Zero means background prefetch is disabled.
func (a Account) OfflineWindow() int {
	if a.OfflineDays == nil || !ValidOfflineDays(*a.OfflineDays) {
		return DefaultOfflineDays
	}
	return *a.OfflineDays
}

// CacheLimitBytes returns the effective per-account body cache limit in bytes.
func (a Account) CacheLimitBytes() int64 {
	if a.CacheLimit <= 0 || !ValidCacheLimit(a.CacheLimit) {
		return DefaultCacheLimit
	}
	return a.CacheLimit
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
	return Store{filepath.Join(dir, service, "mailboxes.json"), Keyring{}}, nil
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
	if a.IMAPCredential != "" {
		return AccountSecret(a.IMAPCredential)
	}
	return AccountSecret(a.ID)
}

func (i Identity) secretKey() string {
	if i.Credential != "" {
		return IdentitySecret(i.Credential)
	}
	return IdentitySecret(i.ID)
}

// DefaultSender adapts the account to the same SMTP and archiving code
// as additional identities. It is never a second record in the config.
func (a Account) DefaultSender() Identity {
	return Identity{ID: a.ID, AccountID: a.ID, Name: a.Name, Email: a.Email, Outgoing: a.Outgoing, Credential: a.SMTPCredential, SentFolder: a.SentFolder, ServerSaves: a.ServerSaves}
}
func (c Config) Senders(a Account) []Identity {
	out := []Identity{a.DefaultSender()}
	for _, i := range c.Identities {
		if i.AccountID == a.ID {
			out = append(out, i)
		}
	}
	return out
}

type credentialWrite struct{ key, old, secret string }

// Publish the entire account in one file replacement. A failed second
// keyring write must not invalidate the previous IMAP or SMTP password.
func (s Store) commit(before, next Config, writes ...credentialWrite) (Config, error) {
	var staged []string
	rollback := func(cause error) (Config, error) {
		for _, key := range staged {
			cause = errors.Join(cause, s.Secrets.Delete(key))
		}
		return before, cause
	}
	for _, w := range writes {
		if w.secret == "" {
			continue
		}
		if err := s.Secrets.Set(w.key, w.secret); err != nil {
			return rollback(err)
		}
		staged = append(staged, w.key)
	}
	if err := s.Save(next); err != nil {
		return rollback(err)
	}
	var cleanup error
	for _, w := range writes {
		if w.old == "" || w.secret == "" {
			continue
		}
		if err := s.Secrets.Delete(w.old); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			cleanup = errors.Join(cleanup, err)
		}
	}
	if cleanup != nil {
		return next, &CleanupError{cleanup}
	}
	return next, nil
}

type CleanupError struct{ Err error }

func (e *CleanupError) Error() string {
	return "配置已保存，旧凭证清理失败: " + e.Err.Error()
}

func (s Store) PutAccount(c Config, a Account, inSecret, outSecret string) (Config, error) {
	if err := validateEmail(a.Email); err != nil {
		return c, err
	}
	if a.OfflineDays != nil && !ValidOfflineDays(*a.OfflineDays) {
		return c, errors.New("自动离线范围无效")
	}
	if a.CacheLimit < 0 || (a.CacheLimit != 0 && !ValidCacheLimit(a.CacheLimit)) {
		return c, errors.New("正文缓存上限无效")
	}
	if err := a.Incoming.Validate(); err != nil {
		return c, fmt.Errorf("IMAP: %w", err)
	}
	if err := a.Outgoing.Validate(); err != nil {
		return c, fmt.Errorf("SMTP: %w", err)
	}
	for _, other := range c.Accounts {
		if a.ID != other.ID && strings.EqualFold(a.Email, other.Email) {
			return c, errors.New("此邮箱已添加，请编辑已有账户")
		}
	}
	next := c
	next.Accounts = slices.Clone(c.Accounts)
	var oldIn, oldOut string
	if a.ID == "" {
		if inSecret == "" || outSecret == "" {
			return c, errors.New("请填写收信和发信密码或授权码")
		}
		a.ID = NewID()
		a.IMAPCredential = ""
		a.SMTPCredential = ""
		next.Accounts = append(next.Accounts, a)
	} else {
		j := slices.IndexFunc(c.Accounts, func(v Account) bool { return v.ID == a.ID })
		if j < 0 {
			return c, errors.New("unknown mailbox")
		}
		old := c.Accounts[j]
		if inSecret == "" && (old.Incoming != a.Incoming || old.Email != a.Email) {
			return c, errors.New("收信设置已更改，请重新输入收信密码")
		}
		if outSecret == "" && (old.Outgoing != a.Outgoing || old.Email != a.Email) {
			return c, errors.New("发信设置已更改，请重新输入发信密码")
		}
		a.IMAPCredential = old.IMAPCredential
		a.SMTPCredential = old.SMTPCredential
		if inSecret != "" {
			oldIn = old.secretKey()
			a.IMAPCredential = NewID()
		}
		if outSecret != "" {
			oldOut = old.DefaultSender().secretKey()
			a.SMTPCredential = NewID()
		}
		next.Accounts[j] = a
	}
	return s.commit(c, next, credentialWrite{a.secretKey(), oldIn, inSecret}, credentialWrite{a.DefaultSender().secretKey(), oldOut, outSecret})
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
	return s.commit(c, next, credentialWrite{i.secretKey(), old, secret})
}
