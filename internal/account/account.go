package account

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"slices"
	"strconv"
	"strings"

	"github.com/weilence/mailvell/internal/account/oauth"
)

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
	Grant                          oauth.Grant `json:",omitzero"`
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

// Protocol identifies a mailbox backend. OAuth alone does not imply a REST API.
type Protocol = oauth.Protocol

const (
	IMAP  = oauth.IMAP
	Gmail = oauth.Gmail
	Graph = oauth.Graph
)

func (a Account) Protocol() Protocol {
	if a.Grant.ID == "" {
		return IMAP
	}
	return a.Grant.Backend()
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
	Grant                      oauth.Grant `json:",omitzero"`
	Credential                 string
	SentFolder                 string
	ServerSaves                bool
	ID, AccountID, Name, Email string
	Outgoing                   Endpoint
}

func AccountSecret(id string) string  { return "imap:" + id }
func IdentitySecret(id string) string { return "smtp:" + id }

func ValidateEmail(email string) error {
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email {
		return errors.New("enter one email address without a display name")
	}
	return nil
}

func (a Account) SecretKey() string {
	if a.IMAPCredential != "" {
		return AccountSecret(a.IMAPCredential)
	}
	return AccountSecret(a.ID)
}

func (i Identity) SecretKey() string {
	if i.Credential != "" {
		return IdentitySecret(i.Credential)
	}
	return IdentitySecret(i.ID)
}

// DefaultSender uses the account backend and needs no separate identity record.
func (a Account) DefaultSender() Identity {
	return Identity{Grant: a.Grant, ID: a.ID, AccountID: a.ID, Name: a.Name, Email: a.Email, Outgoing: a.Outgoing, Credential: a.SMTPCredential, SentFolder: a.SentFolder, ServerSaves: a.ServerSaves}
}

func (a Account) ValidatePasswordEdit(old Account, hasIncoming, hasOutgoing bool) error {
	if ValidateEmail(a.Email) != nil {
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
