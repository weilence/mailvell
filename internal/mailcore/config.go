package mailcore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/roaming"
	"github.com/weilence/mailvell/internal/vault"
	"github.com/zalando/go-keyring"
)

const service = "mailvell"

// configWriteMu serializes read-modify-write updates to mailboxes.json across
// concurrent cache-setting, account and sync-setting saves.
var configWriteMu sync.Mutex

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

type Config struct {
	CLIEnabled     bool       `json:"CLIEnabled,omitempty"`
	CLIQuery       []CLIGrant `json:"CLIQuery,omitempty"`
	Accounts       []account.Account
	Identities     []account.Identity
	Sync           *SyncSettings                `json:"Sync,omitempty"`
	External       map[string]ExternalResources `json:",omitempty"`
	ImageModes     map[string]string            `json:"ImageModes,omitempty"`
	TrackerSources []TrackerSource              `json:"TrackerSources,omitempty"`
	ImageSenders   []ImageSender                `json:"ImageSenders,omitempty"`
	ImageProxy     *ImageProxySettings          `json:"ImageProxy,omitempty"`
}

// EffectiveSync returns the safe global synchronization settings, applying
// defaults when older configurations do not contain this section yet.
func (c Config) EffectiveSync() SyncSettings {
	if c.Sync == nil {
		return DefaultSyncSettings()
	}
	return c.Sync.Effective()
}

type Keyring struct{}

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type Store struct {
	Keys    *vault.Keys
	Path    string
	Secrets account.SecretStore
}

func DefaultConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, service, vault.Directory), nil
}

func (s Store) Load() (Config, error) {
	var c Config
	b, err := s.Keys.ReadFile(s.Path)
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
	return s.Keys.WriteFile(s.Path, b)
}

func (c Config) Senders(a account.Account) []account.Identity {
	out := []account.Identity{a.DefaultSender()}
	for _, i := range c.Identities {
		if i.AccountID == a.ID {
			out = append(out, i)
		}
	}
	return out
}

// AccountByID looks up a mailbox in this configuration snapshot.
func (c Config) AccountByID(id string) (account.Account, bool) {
	for _, ac := range c.Accounts {
		if ac.ID == id {
			return ac, true
		}
	}
	return account.Account{}, false
}

// SenderByID resolves the default or an additional sender of this mailbox.
func (c Config) SenderByID(ac account.Account, id string) (account.Identity, bool) {
	for _, i := range c.Senders(ac) {
		if i.ID == id {
			return i, true
		}
	}
	return account.Identity{}, false
}

// An old key without a replacement is retired only after the config is durable.
type credentialWrite struct{ key, old, secret string }

// Publish the entire account in one file replacement. A failed second
// credential write must not invalidate the previous IMAP or SMTP password.
func (s Store) commit(before, next Config, writes ...credentialWrite) (Config, error) {
	var staged []credentialWrite
	rollback := func(cause error) (Config, error) {
		for _, w := range staged {
			if w.secret != "" {
				if err := s.Secrets.Set(w.key, w.secret); err != nil {
					cause = errors.Join(cause, err)
				}
			} else {
				if err := s.Secrets.Delete(w.key); err != nil {
					cause = errors.Join(cause, err)
				}
			}
		}
		return before, cause
	}
	for _, w := range writes {
		if w.secret == "" {
			continue
		}
		undo := credentialWrite{key: w.key}
		if shared(w.key) && w.key == w.old {
			prev, e := s.Secrets.Get(w.key)
			if e != nil && !errors.Is(e, roaming.ErrMissing) {
				return rollback(e)
			}
			undo.secret = prev
		}
		set := s.Secrets.Set
		if file, ok := s.Secrets.(*vault.FileSecrets); ok && !strings.HasPrefix(w.key, "oauth:") {
			set = file.SetPassword
		}
		if err := set(w.key, w.secret); err != nil {
			return rollback(err)
		}
		staged = append(staged, undo)
	}
	next.CLIQuery = slices.DeleteFunc(slices.Clone(next.CLIQuery), func(g CLIGrant) bool {
		a, ok := next.AccountByID(g.ID)
		return !ok || GrantFor(a) != g
	})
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

func (s Store) PutAccount(c Config, a account.Account, inSecret, outSecret string) (Config, error) {
	return s.putAccount(c, a, inSecret, outSecret, "")
}

func (s Store) putAccount(c Config, a account.Account, inSecret, outSecret, refresh string) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		// Keep concurrently saved global settings even when the caller holds
		// an older configuration snapshot.
		c.Sync = latest.Sync
		c.CLIEnabled, c.CLIQuery = latest.CLIEnabled, latest.CLIQuery
		c.ImageSenders = latest.ImageSenders
		c.ImageModes = latest.ImageModes
		c.External = latest.External
		c.TrackerSources = latest.TrackerSources
		c.ImageProxy = latest.ImageProxy
	}
	if err := account.ValidateEmail(a.Email); err != nil {
		return c, err
	}
	if a.OfflineDays != nil && !account.ValidOfflineDays(*a.OfflineDays) {
		return c, errors.New("自动离线范围无效")
	}
	if a.CacheLimit < 0 || (a.CacheLimit != 0 && !account.ValidCacheLimit(a.CacheLimit)) {
		return c, errors.New("正文缓存上限无效")
	}
	if a.Protocol() == account.IMAP {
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
	if a.Grant != (oauth.Grant{}) {
		p, err := account.OAuthPresetFor(a.Grant.Provider, a.Protocol(), a.Email)
		if err != nil || a.Grant.ID == "" || a.Incoming != p.Incoming || a.Outgoing != p.Outgoing || inSecret != "" || outSecret != "" {
			return c, errors.New("OAuth 账号不能修改登录地址或使用密码")
		}
		var oldKey, oldSMTP string
		if a.ID == "" {
			if refresh == "" {
				return c, oauth.ErrReauthorize
			}
			a.ID = NewID()
			next.Accounts = append(next.Accounts, a)
		} else {
			j := slices.IndexFunc(c.Accounts, func(v account.Account) bool { return v.ID == a.ID })
			if j < 0 {
				return c, errors.New("找不到授权邮箱")
			}
			old := c.Accounts[j]
			if old.Email != a.Email || (refresh == "" && a.Grant != old.Grant) {
				return c, errors.New("授权账号不匹配")
			}
			if old.Grant.ID == "" && old.UpgradeProvider() == a.Grant.Provider {
				if !Discoverable(old) || s.Keys.IsPlain() {
					oldKey, oldSMTP = old.SecretKey(), old.DefaultSender().SecretKey()
				}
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
	var prior account.Account
	index := len(c.Accounts)
	if a.ID == "" {
		if inSecret == "" || outSecret == "" {
			return c, errors.New("请填写收信和发信密码或授权码")
		}
		a.ID = NewID()
		next.Accounts = append(next.Accounts, account.Account{})
	} else {
		index = slices.IndexFunc(c.Accounts, func(v account.Account) bool { return v.ID == a.ID })
		if index < 0 {
			return c, errors.New("unknown mailbox")
		}
		prior = c.Accounts[index]
		if prior.Grant.ID != "" {
			return c, errors.New("请使用浏览器重新授权")
		}
		if err := a.ValidatePasswordEdit(prior, inSecret != "", outSecret != ""); err != nil {
			return c, err
		}
	}
	a.IMAPCredential, a.SMTPCredential = prior.IMAPCredential, prior.SMTPCredential
	if err := s.preparePair(&a, prior, &inSecret, &outSecret); err != nil {
		return c, err
	}
	var oldIn, oldOut string
	if prior.ID != "" {
		// A different shared pair may still be in use on another device.
		if s.Keys.IsPlain() || !Discoverable(prior) || a.IMAPCredential == prior.IMAPCredential {
			if inSecret != "" {
				oldIn = prior.SecretKey()
			}
			if outSecret != "" {
				oldOut = prior.DefaultSender().SecretKey()
			}
		}
		if !Discoverable(a) || s.Keys.IsPlain() {
			if inSecret != "" {
				a.IMAPCredential = NewID()
			}
			if outSecret != "" {
				a.SMTPCredential = NewID()
			}
		}
	}
	next.Accounts[index] = a
	return s.commitMailbox(c, next, index, credentialWrite{a.SecretKey(), oldIn, inSecret}, credentialWrite{a.DefaultSender().SecretKey(), oldOut, outSecret})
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

func (s Store) AddIdentity(c Config, i account.Identity, secret string) (Config, error) {
	i.ID = ""
	return s.PutIdentity(c, i, secret)
}

func (s Store) PutIdentity(c Config, i account.Identity, secret string) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		c.Sync = latest.Sync
		c.CLIEnabled, c.CLIQuery = latest.CLIEnabled, latest.CLIQuery
		c.ImageSenders = latest.ImageSenders
		c.ImageModes = latest.ImageModes
		c.External = latest.External
		c.TrackerSources = latest.TrackerSources
		c.ImageProxy = latest.ImageProxy
	}
	if i.Grant != (oauth.Grant{}) {
		return c, errors.New("独立发件身份需要单独的 SMTP 凭证")
	}
	if err := account.ValidateEmail(i.Email); err != nil {
		return c, err
	}
	if err := i.Outgoing.Validate(); err != nil {
		return c, err
	}
	if secret == "" {
		return c, errors.New("请填写 SMTP 密码或授权码")
	}
	if !slices.ContainsFunc(c.Accounts, func(a account.Account) bool { return i.AccountID == a.ID }) {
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
		j := slices.IndexFunc(c.Identities, func(v account.Identity) bool { return i.ID == v.ID && i.AccountID == v.AccountID })
		if j < 0 {
			return c, errors.New("unknown identity")
		}
		old = c.Identities[j].SecretKey()
		i.Credential = NewID()
		next.Identities[j] = i
	}
	return s.commit(c, next, credentialWrite{i.SecretKey(), old, secret})
}

func (s Store) DeleteAccount(c Config, id string) (Config, error) {
	return s.RemoveAccount(c, id, false)
}
func (s Store) RemoveAccount(c Config, id string, forget bool) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		next = latest
	}
	ac, ok := next.AccountByID(id)
	if !ok || id == "" {
		return c, errors.New("找不到要删除的邮箱")
	}
	var writes []credentialWrite
	if ac.Grant.ID != "" {
		writes = append(writes, credentialWrite{old: ac.Grant.Key()})
	} else if forget || !Discoverable(ac) || s.Keys.IsPlain() {
		writes = append(writes, credentialWrite{old: ac.SecretKey()}, credentialWrite{old: ac.DefaultSender().SecretKey()})
	}
	for _, i := range next.Identities {
		if i.AccountID == id {
			writes = append(writes, credentialWrite{old: i.SecretKey()})
		}
	}
	next.Accounts = slices.DeleteFunc(slices.Clone(next.Accounts), func(a account.Account) bool { return a.ID == id })
	next.Identities = slices.DeleteFunc(slices.Clone(next.Identities), func(i account.Identity) bool { return i.AccountID == id })
	next.ImageModes = maps.Clone(next.ImageModes)
	delete(next.ImageModes, id)
	next.External = maps.Clone(next.External)
	delete(next.External, id)
	next.TrackerSources = slices.DeleteFunc(slices.Clone(next.TrackerSources), func(r TrackerSource) bool { return r.AccountID == id })
	next.ImageSenders = slices.DeleteFunc(slices.Clone(next.ImageSenders), func(r ImageSender) bool { return r.AccountID == id })
	return s.commit(c, next, writes...)
}
