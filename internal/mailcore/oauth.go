package mailcore

import (
	"context"
	"errors"
	"net/smtp"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailauth"
)

type login struct {
	secret string
	oauth  bool
}

func (c Client) credentials(ctx context.Context, g mailauth.Grant, ep account.Endpoint, incoming bool, key string) (login, error) {
	if g.Backend() != account.IMAP {
		return login{}, errors.New("Google 授权仅用于 Gmail API")
	}
	if g == (mailauth.Grant{}) {
		secret, err := c.Secrets.Get(key)
		return login{secret: secret}, err
	}
	p, err := account.OAuthPresetFor(g.Provider, account.IMAP, ep.Username)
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
func (c Client) AuthorizeMailbox(ctx context.Context, st Store, cfg Config, a account.Account, provider mailauth.Provider, protocol account.Protocol, open func(string) error) (Config, error) {
	p, err := account.OAuthPresetFor(provider, protocol, a.Email)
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
	if protocol == account.Gmail {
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
