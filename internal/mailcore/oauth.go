package mailcore

import (
	"context"
	"errors"
	"net/smtp"
	"strings"

	"github.com/weilence/mailvell/internal/mailauth"
)

// OAuthPreset also supports custom domains when the user explicitly chooses
// Google Workspace or Microsoft 365. Never derive a token destination from MX.
func OAuthPreset(p mailauth.Provider, email string) (Preset, error) {
	return OAuthPresetFor(p, p.DefaultProtocol(), email)
}

func OAuthPresetFor(p mailauth.Provider, protocol Protocol, email string) (Preset, error) {
	if !p.Supports(protocol) {
		return Preset{}, errors.New("服务商不支持此连接方式")
	}
	if validateEmail(email) != nil || strings.ContainsAny(email, "\r\n\x01") {
		return Preset{}, errors.New("请先填写完整的邮箱地址")
	}
	preset := Preset{
		Browser: p, BrowserOnly: true,
		Incoming:    Endpoint{Host: "outlook.office365.com", Port: "993", Security: "TLS", Username: email},
		Outgoing:    Endpoint{Host: "smtp.office365.com", Port: "587", Security: "STARTTLS", Username: email},
		ServerSaves: true,
	}
	switch p {
	case mailauth.Google:
		if protocol == IMAP {
			preset.Provider = "Google"
			preset.Incoming.Host = "imap.gmail.com"
			preset.Outgoing.Host = "smtp.gmail.com"
			return preset, nil
		}
		return Preset{Provider: "Google", Browser: p, BrowserOnly: true, ServerSaves: true}, nil
	case mailauth.Outlook:
		preset.Provider = "Outlook.com"
		preset.Outgoing.Host = "smtp-mail.outlook.com"
	case mailauth.Microsoft365:
		preset.Provider = "Microsoft 365"
	default:
		return Preset{}, errors.New("不支持的邮箱授权服务")
	}
	return preset, nil
}

// UpgradeProvider only offers password replacement for matching default
// servers. A custom SMTP relay must not be silently replaced.
func (a Account) UpgradeProvider() mailauth.Provider {
	if a.ID == "" || a.Grant.ID != "" {
		return ""
	}
	for _, provider := range []mailauth.Provider{mailauth.Google, mailauth.Outlook, mailauth.Microsoft365} {
		p, err := OAuthPresetFor(provider, IMAP, a.Email)
		if err != nil || a.Incoming != p.Incoming {
			continue
		}
		if provider == mailauth.Google && a.Outgoing.Security == "TLS" {
			p.Outgoing.Security = "TLS"
			p.Outgoing.Port = "465"
		}
		if a.Outgoing == p.Outgoing {
			return provider
		}
	}
	return ""
}

type login struct {
	secret string
	oauth  bool
}

func (c Client) credentials(ctx context.Context, g mailauth.Grant, ep Endpoint, incoming bool, key string) (login, error) {
	if g.Backend() != IMAP {
		return login{}, errors.New("Google 授权仅用于 Gmail API")
	}
	if g == (mailauth.Grant{}) {
		secret, err := c.Secrets.Get(key)
		return login{secret: secret}, err
	}
	p, err := OAuthPresetFor(g.Provider, IMAP, ep.Username)
	if err != nil || (incoming && p.Incoming != ep) || (!incoming && p.Outgoing != ep) {
		return login{}, errors.New("授权服务器与服务商不匹配")
	}
	access, err := c.OAuth.Access(ctx, g)
	return login{secret: access, oauth: true}, err
}

type xoauth2 struct{ user, token string }

func (x xoauth2) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + x.user + "\x01auth=Bearer " + x.token + "\x01\x01"), nil
}

// Gmail sends a JSON challenge on failure. Acknowledge it without echoing it.
func (x xoauth2) Next([]byte) ([]byte, error) { return []byte{}, nil }

type smtpOAuth struct{ xoauth2 }

func (x smtpOAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("OAuth 发信需要 TLS")
	}
	return x.xoauth2.Start()
}
func (x smtpOAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}

// AuthorizeMailbox verifies the provider account before storing its grant.
func (c Client) AuthorizeMailbox(ctx context.Context, st Store, cfg Config, a Account, provider mailauth.Provider, protocol Protocol, open func(string) error) (Config, error) {
	p, err := OAuthPresetFor(provider, protocol, a.Email)
	if err != nil {
		return cfg, err
	}
	for _, other := range cfg.Accounts {
		if strings.EqualFold(other.Email, a.Email) && other.ID != a.ID {
			return cfg, errors.New("此邮箱已添加，请在账号管理中重新授权")
		}
	}
	if c.OAuth == nil {
		return cfg, errors.New("未配置浏览器授权")
	}
	token, err := c.OAuth.Authorize(ctx, provider, protocol, a.Email, open)
	if err != nil {
		return cfg, err
	}
	if protocol == Gmail {
		err = verifyGmail(ctx, a.Email, token.AccessToken)
		a.ServerSaves = true
		a.SentFolder = ""
	} else {
		err = c.verifyMailbox(ctx, p, login{secret: token.AccessToken, oauth: true})
	}
	if err != nil {
		return cfg, err
	}
	a.Incoming, a.Outgoing = p.Incoming, p.Outgoing
	if a.ID == "" {
		a.ServerSaves = p.ServerSaves
	}
	old := a.Grant
	a.Grant = mailauth.Grant{Provider: provider, Protocol: protocol, ID: NewID()}
	var next Config
	var warning *CleanupError
	err = c.OAuth.Install(ctx, old, a.Grant, token, func(refresh string) error {
		var saveErr error
		next, saveErr = st.putAccount(cfg, a, "", "", refresh)
		if errors.As(saveErr, &warning) {
			return nil
		}
		return saveErr
	})
	if err != nil {
		return cfg, err
	}
	if warning != nil {
		return next, warning
	}
	return next, nil
}
