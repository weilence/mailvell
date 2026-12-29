package mailcore

import (
	"context"
	"errors"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/protocol/gmail"
	"github.com/weilence/mailvell/internal/protocol/graph"
)

// AuthorizeMailbox verifies the provider account before storing its grant.
func (c Client) AuthorizeMailbox(ctx context.Context, st Store, cfg Config, a account.Account, provider oauth.Provider, mode account.Protocol, open func(string) error) (Config, error) {
	p, err := account.OAuthPresetFor(provider, mode, a.Email)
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
	token, err := c.OAuth.Authorize(ctx, provider, mode, a.Email, open)
	if err != nil {
		return cfg, err
	}
	if mode == account.Graph {
		err = graph.Verify(ctx, a.Email, token.AccessToken)
	} else if mode == account.Gmail {
		err = gmail.Verify(ctx, a.Email, token.AccessToken)
		a.ServerSaves = true
		a.SentFolder = ""
	} else {
		err = c.verifyMailbox(ctx, p, protocol.Login{Secret: token.AccessToken, OAuth: true})
	}
	if err != nil {
		return cfg, err
	}
	a.Incoming, a.Outgoing = p.Incoming, p.Outgoing
	if a.ID == "" {
		a.ServerSaves = p.ServerSaves
	}
	old := a.Grant
	a.Grant = oauth.Grant{Provider: provider, Protocol: mode, ID: NewID()}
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
