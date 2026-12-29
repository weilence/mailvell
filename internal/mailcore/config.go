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
	"sync"

	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/zalando/go-keyring"
)

const service = "mailvell"

// configWriteMu serializes read-modify-write updates to mailboxes.json across
// concurrent cache-setting, account and sync-setting saves.
var configWriteMu sync.Mutex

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
	Grant                          mailauth.Grant `json:",omitzero"`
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

// SyncSettings holds explicit overrides for global background-sync timing
// and draft autosave debounce. Durations are stored as integer seconds or
// milliseconds to keep mailboxes.json readable and validation explicit. A
// zero/omitted field means "not set" and uses DefaultSyncSettings.
type SyncSettings struct {
	InboxIdleSafetySeconds    int `json:"InboxIdleSafetySeconds,omitempty"`
	InboxPollSeconds          int `json:"InboxPollSeconds,omitempty"`
	SelectedFolderSeconds     int `json:"SelectedFolderSeconds,omitempty"`
	OtherFolderSeconds        int `json:"OtherFolderSeconds,omitempty"`
	FolderListSeconds         int `json:"FolderListSeconds,omitempty"`
	IdleWaitSeconds           int `json:"IdleWaitSeconds,omitempty"`
	BackoffBaseSeconds        int `json:"BackoffBaseSeconds,omitempty"`
	BackoffMaxSeconds         int `json:"BackoffMaxSeconds,omitempty"`
	JobTimeoutSeconds         int `json:"JobTimeoutSeconds,omitempty"`
	DraftDebounceMilliseconds int `json:"DraftDebounceMilliseconds,omitempty"`
}

const (
	DefaultInboxIdleSafetySeconds    = 15 * 60
	DefaultInboxPollSeconds          = 60
	DefaultSelectedFolderSeconds     = 60
	DefaultOtherFolderSeconds        = 15 * 60
	DefaultFolderListSeconds         = 15 * 60
	DefaultIdleWaitSeconds           = 20 * 60
	DefaultBackoffBaseSeconds        = 5
	DefaultBackoffMaxSeconds         = 5 * 60
	DefaultJobTimeoutSeconds         = 3 * 60
	DefaultDraftDebounceMilliseconds = 800
)

// DefaultSyncSettings returns the documented defaults. The IDLE wait cap is
// intentionally below the RFC-recommended 29 minutes.
func DefaultSyncSettings() SyncSettings {
	return SyncSettings{
		InboxIdleSafetySeconds:    DefaultInboxIdleSafetySeconds,
		InboxPollSeconds:          DefaultInboxPollSeconds,
		SelectedFolderSeconds:     DefaultSelectedFolderSeconds,
		OtherFolderSeconds:        DefaultOtherFolderSeconds,
		FolderListSeconds:         DefaultFolderListSeconds,
		IdleWaitSeconds:           DefaultIdleWaitSeconds,
		BackoffBaseSeconds:        DefaultBackoffBaseSeconds,
		BackoffMaxSeconds:         DefaultBackoffMaxSeconds,
		JobTimeoutSeconds:         DefaultJobTimeoutSeconds,
		DraftDebounceMilliseconds: DefaultDraftDebounceMilliseconds,
	}
}

func effectiveSyncValue(v, def, lo, hi int) int {
	if v < lo || v > hi {
		return def
	}
	return v
}

// Effective returns defaults for unset, out-of-range or reversed values.
// This keeps hand-edited or older mailboxes.json files safe without writing
// migration code; new values still go through Validate before saving.
func (s SyncSettings) Effective() SyncSettings {
	d := DefaultSyncSettings()
	out := SyncSettings{
		InboxIdleSafetySeconds:    effectiveSyncValue(s.InboxIdleSafetySeconds, d.InboxIdleSafetySeconds, 30, 86400),
		InboxPollSeconds:          effectiveSyncValue(s.InboxPollSeconds, d.InboxPollSeconds, 5, 86400),
		SelectedFolderSeconds:     effectiveSyncValue(s.SelectedFolderSeconds, d.SelectedFolderSeconds, 5, 86400),
		OtherFolderSeconds:        effectiveSyncValue(s.OtherFolderSeconds, d.OtherFolderSeconds, 10, 86400),
		FolderListSeconds:         effectiveSyncValue(s.FolderListSeconds, d.FolderListSeconds, 10, 86400),
		IdleWaitSeconds:           effectiveSyncValue(s.IdleWaitSeconds, d.IdleWaitSeconds, 30, 1680),
		BackoffBaseSeconds:        effectiveSyncValue(s.BackoffBaseSeconds, d.BackoffBaseSeconds, 1, 3600),
		BackoffMaxSeconds:         effectiveSyncValue(s.BackoffMaxSeconds, d.BackoffMaxSeconds, 1, 86400),
		JobTimeoutSeconds:         effectiveSyncValue(s.JobTimeoutSeconds, d.JobTimeoutSeconds, 5, 1800),
		DraftDebounceMilliseconds: effectiveSyncValue(s.DraftDebounceMilliseconds, d.DraftDebounceMilliseconds, 100, 60000),
	}
	if out.BackoffBaseSeconds > out.BackoffMaxSeconds {
		out.BackoffBaseSeconds = d.BackoffBaseSeconds
		out.BackoffMaxSeconds = d.BackoffMaxSeconds
	}
	return out
}

// Overrides returns only the explicit values that survive the same
// sanitization as Effective and differ from the documented defaults. Unset,
// default-valued or ignored invalid entries are zero so a form can show the
// defaults as placeholders instead of filling them in.
func (s SyncSettings) Overrides() SyncSettings {
	eff := s.Effective()
	def := DefaultSyncSettings()
	keep := func(v, defaultValue, effective int) int {
		if v != 0 && v == effective && v != defaultValue {
			return v
		}
		return 0
	}
	return SyncSettings{
		InboxIdleSafetySeconds:    keep(s.InboxIdleSafetySeconds, def.InboxIdleSafetySeconds, eff.InboxIdleSafetySeconds),
		InboxPollSeconds:          keep(s.InboxPollSeconds, def.InboxPollSeconds, eff.InboxPollSeconds),
		SelectedFolderSeconds:     keep(s.SelectedFolderSeconds, def.SelectedFolderSeconds, eff.SelectedFolderSeconds),
		OtherFolderSeconds:        keep(s.OtherFolderSeconds, def.OtherFolderSeconds, eff.OtherFolderSeconds),
		FolderListSeconds:         keep(s.FolderListSeconds, def.FolderListSeconds, eff.FolderListSeconds),
		IdleWaitSeconds:           keep(s.IdleWaitSeconds, def.IdleWaitSeconds, eff.IdleWaitSeconds),
		BackoffBaseSeconds:        keep(s.BackoffBaseSeconds, def.BackoffBaseSeconds, eff.BackoffBaseSeconds),
		BackoffMaxSeconds:         keep(s.BackoffMaxSeconds, def.BackoffMaxSeconds, eff.BackoffMaxSeconds),
		JobTimeoutSeconds:         keep(s.JobTimeoutSeconds, def.JobTimeoutSeconds, eff.JobTimeoutSeconds),
		DraftDebounceMilliseconds: keep(s.DraftDebounceMilliseconds, def.DraftDebounceMilliseconds, eff.DraftDebounceMilliseconds),
	}
}

// Validate checks the editor/persistence ranges and ordering constraints.
// Zero fields mean "not set" and are valid; an explicitly entered zero is
// rejected by the settings form before reaching this method.
func (s SyncSettings) Validate() error {
	checks := []struct {
		name, unit string
		value      int
		lo, hi     int
	}{
		{"收件箱 IDLE 安全核对", "秒", s.InboxIdleSafetySeconds, 30, 86400},
		{"无 IDLE 收件箱轮询", "秒", s.InboxPollSeconds, 5, 86400},
		{"当前文件夹检查", "秒", s.SelectedFolderSeconds, 5, 86400},
		{"其他文件夹低频检查", "秒", s.OtherFolderSeconds, 10, 86400},
		{"文件夹列表刷新", "秒", s.FolderListSeconds, 10, 86400},
		{"IDLE 单次最长等待", "秒", s.IdleWaitSeconds, 30, 1680},
		{"失败退避起点", "秒", s.BackoffBaseSeconds, 1, 3600},
		{"失败退避上限", "秒", s.BackoffMaxSeconds, 1, 86400},
		{"同步任务超时", "秒", s.JobTimeoutSeconds, 5, 1800},
		{"草稿自动保存防抖", "毫秒", s.DraftDebounceMilliseconds, 100, 60000},
	}
	for _, check := range checks {
		if check.value == 0 {
			continue
		}
		if check.value < check.lo || check.value > check.hi {
			return fmt.Errorf("%s需为 %d–%d %s（当前 %d）", check.name, check.lo, check.hi, check.unit, check.value)
		}
	}
	base, limit := s.BackoffBaseSeconds, s.BackoffMaxSeconds
	if base == 0 {
		base = DefaultBackoffBaseSeconds
	}
	if limit == 0 {
		limit = DefaultBackoffMaxSeconds
	}
	if base > limit {
		return fmt.Errorf("失败退避上限不能小于起点（%d 秒 < %d 秒）", limit, base)
	}
	return nil
}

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
	Grant                      mailauth.Grant `json:",omitzero"`
	Credential                 string
	SentFolder                 string
	ServerSaves                bool
	ID, AccountID, Name, Email string
	Outgoing                   Endpoint
}

type Config struct {
	Accounts     []Account
	Identities   []Identity
	Sync         *SyncSettings       `json:"Sync,omitempty"`
	ImageSenders []ImageSender       `json:"ImageSenders,omitempty"`
	ImageProxy   *ImageProxySettings `json:"ImageProxy,omitempty"`
}

// EffectiveSync returns the safe global synchronization settings, applying
// defaults when older configurations do not contain this section yet.
func (c Config) EffectiveSync() SyncSettings {
	if c.Sync == nil {
		return DefaultSyncSettings()
	}
	return c.Sync.Effective()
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
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	return s.saveUnlocked(c)
}

func (s Store) saveUnlocked(c Config) error {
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

// DefaultSender uses the account backend and needs no separate identity record.
func (a Account) DefaultSender() Identity {
	return Identity{Grant: a.Grant, ID: a.ID, AccountID: a.ID, Name: a.Name, Email: a.Email, Outgoing: a.Outgoing, Credential: a.SMTPCredential, SentFolder: a.SentFolder, ServerSaves: a.ServerSaves}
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

// AccountByID looks up a mailbox in this configuration snapshot.
func (c Config) AccountByID(id string) (Account, bool) {
	for _, ac := range c.Accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return Account{}, false
}

// SenderByID resolves the default or an additional sender of this mailbox.
func (c Config) SenderByID(ac Account, id string) (Identity, bool) {
	for _, i := range c.Senders(ac) {
		if i.ID == id {
			return i, true
		}
	}
	return Identity{}, false
}

// An old key without a replacement is retired only after the config is durable.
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
	if err := s.saveUnlocked(next); err != nil {
		return rollback(err)
	}
	var cleanup error
	for _, w := range writes {
		if w.old == "" || w.key == w.old {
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
	return s.putAccount(c, a, inSecret, outSecret, "")
}

// ValidatePasswordEdit checks a saved mailbox without touching its credentials.
func (a Account) ValidatePasswordEdit(old Account, hasIncoming, hasOutgoing bool) error {
	if validateEmail(a.Email) != nil {
		return errors.New("请填写完整的邮箱地址")
	}
	if a.Incoming.Validate() != nil {
		return errors.New("请检查 IMAP 服务器、端口和登录名")
	}
	if a.Outgoing.Validate() != nil {
		return errors.New("请检查 SMTP 服务器、端口和登录名")
	}
	if !hasIncoming && (old.Incoming != a.Incoming || old.Email != a.Email) {
		return errors.New("收信设置已更改，请重新输入收信密码")
	}
	if !hasOutgoing && (old.Outgoing != a.Outgoing || old.Email != a.Email) {
		return errors.New("发信设置已更改，请重新输入发信密码")
	}
	return nil
}

func (s Store) putAccount(c Config, a Account, inSecret, outSecret, refresh string) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		// Keep concurrently saved global settings even when the caller holds
		// an older configuration snapshot.
		c.Sync = latest.Sync
		c.ImageSenders = latest.ImageSenders
		c.ImageProxy = latest.ImageProxy
	}
	if err := validateEmail(a.Email); err != nil {
		return c, err
	}
	if a.OfflineDays != nil && !ValidOfflineDays(*a.OfflineDays) {
		return c, errors.New("自动离线范围无效")
	}
	if a.CacheLimit < 0 || (a.CacheLimit != 0 && !ValidCacheLimit(a.CacheLimit)) {
		return c, errors.New("正文缓存上限无效")
	}
	if a.Protocol() == IMAP {
		if err := a.Incoming.Validate(); err != nil {
			return c, fmt.Errorf("IMAP: %w", err)
		}
		if err := a.Outgoing.Validate(); err != nil {
			return c, fmt.Errorf("SMTP: %w", err)
		}
	} else {
		a.ServerSaves = true
		a.SentFolder = ""
	}
	for _, other := range c.Accounts {
		if a.ID != other.ID && strings.EqualFold(a.Email, other.Email) {
			return c, errors.New("此邮箱已添加，请编辑已有账户")
		}
	}
	next := c
	next.Accounts = slices.Clone(c.Accounts)
	if a.Grant != (mailauth.Grant{}) {
		p, err := OAuthPresetFor(a.Grant.Provider, a.Protocol(), a.Email)
		if err != nil || a.Grant.ID == "" || a.Incoming != p.Incoming || a.Outgoing != p.Outgoing || inSecret != "" || outSecret != "" {
			return c, errors.New("OAuth 账号不能修改登录地址或使用密码")
		}
		var oldKey, oldSMTP string
		if a.ID == "" {
			if refresh == "" {
				return c, mailauth.ErrReauthorize
			}
			a.ID = NewID()
			next.Accounts = append(next.Accounts, a)
		} else {
			j := slices.IndexFunc(c.Accounts, func(v Account) bool { return v.ID == a.ID })
			if j < 0 {
				return c, errors.New("找不到授权邮箱")
			}
			old := c.Accounts[j]
			if old.Email != a.Email || (refresh == "" && a.Grant != old.Grant) {
				return c, errors.New("授权账号不匹配")
			}
			if old.Grant.ID == "" && old.UpgradeProvider() == a.Grant.Provider {
				oldKey, oldSMTP = old.secretKey(), old.DefaultSender().secretKey()
				a.IMAPCredential, a.SMTPCredential = "", ""
			} else if old.Grant.Provider != a.Grant.Provider {
				return c, errors.New("授权账号不匹配")
			} else {
				oldKey = old.Grant.Key()
			}
			next.Accounts[j] = a
		}
		return s.commit(c, next, credentialWrite{a.Grant.Key(), oldKey, refresh}, credentialWrite{old: oldSMTP})
	}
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
		if old.Grant.ID != "" {
			return c, errors.New("请使用浏览器重新授权")
		}
		if err := a.ValidatePasswordEdit(old, inSecret != "", outSecret != ""); err != nil {
			return c, err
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

// PutSyncSettings persists only global scheduling and autosave timings. It
// leaves accounts, identities and credentials untouched.
func (s Store) PutSyncSettings(c Config, settings SyncSettings) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if err := settings.Validate(); err != nil {
		return c, err
	}
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		// Accounts/identities may have been saved by another page while the
		// sync form was open. Only the Sync section belongs to this update.
		next = latest
	}
	copy := settings.Overrides()
	if copy == (SyncSettings{}) {
		next.Sync = nil
	} else {
		next.Sync = &copy
	}
	if err := s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}

func (s Store) loadExisting() (Config, bool, error) {
	if _, err := os.Stat(s.Path); errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	} else if err != nil {
		return Config{}, false, err
	}
	c, err := s.Load()
	if err != nil {
		return Config{}, true, err
	}
	return c, true, nil
}

func (s Store) AddIdentity(c Config, i Identity, secret string) (Config, error) {
	i.ID = ""
	return s.PutIdentity(c, i, secret)
}

func (s Store) PutIdentity(c Config, i Identity, secret string) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		c.Sync = latest.Sync
		c.ImageSenders = latest.ImageSenders
		c.ImageProxy = latest.ImageProxy
	}
	if i.Grant != (mailauth.Grant{}) {
		return c, errors.New("独立发件身份需要单独的 SMTP 凭证")
	}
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
