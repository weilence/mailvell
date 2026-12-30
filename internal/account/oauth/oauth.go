// Package oauth handles interactive desktop authorization and shared
// access-token renewal. Mail protocols never receive refresh tokens.
package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

type Provider string

const (
	Google       Provider = "google"
	Outlook      Provider = "outlook"
	Microsoft365 Provider = "microsoft365"
)

type Protocol string

const (
	IMAP  Protocol = "imap"
	Gmail Protocol = "gmail"
	Graph Protocol = "graph"
)

func (p Provider) DefaultProtocol() Protocol {
	if p == Google {
		return Gmail
	}
	return IMAP
}

func (p Provider) Supports(protocol Protocol) bool {
	switch p {
	case Google:
		return protocol == Gmail || protocol == IMAP
	case Outlook, Microsoft365:
		return protocol == IMAP || protocol == Graph
	}
	return false
}

// Grant is the only authorization metadata persisted with a mailbox.
type Grant struct {
	Provider Provider
	Protocol Protocol `json:",omitempty"`
	ID       string
}

func (g Grant) Backend() Protocol {
	if g.Protocol == "" {
		return g.Provider.DefaultProtocol()
	}
	return g.Protocol
}

func (g Grant) Key() string { return "oauth:" + string(g.Provider) + ":" + g.ID }

func config(p Provider, protocol Protocol) (oauth2.Config, error) {
	var c oauth2.Config
	if !p.Supports(protocol) {
		return c, errors.New("服务商不支持此连接方式")
	}
	var id string
	switch p {
	case Google:
		id = "MAILVELL_GOOGLE_CLIENT_ID"
		c.ClientSecret = os.Getenv("MAILVELL_GOOGLE_CLIENT_SECRET")
		c.Endpoint = oauth2.Endpoint{AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token"}
		if protocol == IMAP {
			c.Scopes = []string{"https://mail.google.com/"}
		} else {
			c.Scopes = []string{"https://www.googleapis.com/auth/gmail.modify"}
		}
	case Outlook, Microsoft365:
		id = "MAILVELL_MICROSOFT_CLIENT_ID"
		const base = "https://login.microsoftonline.com/common/oauth2/v2.0/"
		c.Endpoint = oauth2.Endpoint{AuthURL: base + "authorize", TokenURL: base + "token"}
		c.Scopes = []string{"offline_access", "https://outlook.office.com/IMAP.AccessAsUser.All", "https://outlook.office.com/SMTP.Send"}
		if protocol == Graph {
			c.Scopes = []string{"offline_access", "https://graph.microsoft.com/User.Read", "https://graph.microsoft.com/Mail.ReadWrite", "https://graph.microsoft.com/Mail.Send"}
		}
	default:
		return c, errors.New("不支持的授权服务")
	}
	c.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	c.ClientID = strings.TrimSpace(os.Getenv(id))
	if c.ClientID == "" {
		return c, fmt.Errorf("应用未配置 %s，请参阅 OAuth 配置说明", id)
	}
	return c, nil
}

var ErrReauthorize = errors.New("邮箱授权已失效，请在账号管理中重新授权")

type Secrets interface {
	Get(string) (string, error)
	Set(string, string) error
}

type Manager struct {
	secrets Secrets
	config  func(Provider, Protocol) (oauth2.Config, error)
	slots   sync.Map // Grant -> *slot, shared by IMAP and SMTP
}
type slot struct {
	busy    chan struct{}
	access  string
	expires time.Time
}

func New(secrets Secrets) *Manager { return &Manager{secrets: secrets, config: config} }

func tokenContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}

// Access serializes concurrent refreshes for a single grant. Microsoft may
// replace the refresh token on every exchange.
func (m *Manager) Access(ctx context.Context, g Grant) (string, error) {
	if m == nil || g.ID == "" {
		return "", ErrReauthorize
	}
	s, err := m.acquire(ctx, g)
	if err != nil {
		return "", err
	}
	defer s.release()
	if s.access != "" && time.Until(s.expires) > time.Minute {
		return s.access, nil
	}
	c, err := m.config(g.Provider, g.Backend())
	if err != nil {
		return "", err
	}
	refresh, err := m.secrets.Get(g.Key())
	if err != nil || refresh == "" {
		return "", errors.New("无法读取邮箱授权，请检查凭证存储或重新授权")
	}
	t, err := c.TokenSource(tokenContext(ctx), &oauth2.Token{RefreshToken: refresh}).Token()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var r *oauth2.RetrieveError
		if errors.As(err, &r) && r.ErrorCode == "invalid_grant" {
			return "", ErrReauthorize
		}
		return "", errors.New("刷新邮箱授权失败，请检查网络和应用配置")
	}
	if t.RefreshToken != "" && t.RefreshToken != refresh {
		if err = m.secrets.Set(g.Key(), t.RefreshToken); err != nil {
			return "", errors.New("无法保存新的刷新令牌，请检查凭证存储并重新授权")
		}
	}
	s.access, s.expires = t.AccessToken, t.Expiry
	return s.access, nil
}

func (m *Manager) acquire(ctx context.Context, g Grant) (*slot, error) {
	v, _ := m.slots.LoadOrStore(g, &slot{busy: make(chan struct{}, 1)})
	s := v.(*slot)
	select {
	case s.busy <- struct{}{}:
		return s, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (s *slot) release() { <-s.busy }

// Install waits for any earlier refresh to finish before replacing its
// stored credential. Only publish the new access token after a successful save.
func (m *Manager) Install(ctx context.Context, old, next Grant, token *oauth2.Token, save func(string) error) error {
	var previous *slot
	if old.ID != "" {
		s, err := m.acquire(ctx, old)
		if err != nil {
			return err
		}
		defer s.release()
		previous = s
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := save(token.RefreshToken); err != nil {
		return err
	}
	if previous != nil {
		previous.access = ""
		m.slots.Delete(old)
	}
	m.slots.Store(next, &slot{busy: make(chan struct{}, 1), access: token.AccessToken, expires: token.Expiry})
	return nil
}

// Remove serializes local grant removal with refresh token rotation.
func (m *Manager) Remove(ctx context.Context, g Grant, save func() error) error {
	s, err := m.acquire(ctx, g)
	if err != nil {
		return err
	}
	defer s.release()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := save(); err != nil {
		return err
	}
	s.access = ""
	m.slots.Delete(g)
	return nil
}
