package mailcore

import (
	smtpclient "github.com/weilence/mailvell/internal/protocol/smtp"

	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/protocol"
	imapadapter "github.com/weilence/mailvell/internal/protocol/imap"
	"github.com/weilence/mailvell/internal/vault"
)

// LOGIN can succeed even when the provider denies mailbox access.
// EXAMINE opens the inbox read-only without fetching any messages.
func (c Client) VerifyPreset(ctx context.Context, p account.Preset, secret string) error {
	return c.verifyMailbox(ctx, p, protocol.Login{Secret: secret})
}

func (c Client) verifyMailbox(ctx context.Context, p account.Preset, auth protocol.Login) error {
	return c.verifyPair(ctx, p, auth, auth)
}
func (c Client) VerifyPasswords(ctx context.Context, p account.Preset, in, out string) error {
	return c.verifyPair(ctx, p, protocol.Login{Secret: in}, protocol.Login{Secret: out})
}
func (c Client) verifyPair(ctx context.Context, p account.Preset, auth, out protocol.Login) error {
	if err := p.Incoming.Validate(); err != nil {
		return err
	}
	if err := p.Outgoing.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	im, err := imapadapter.Client(c).Login(ctx, p.Incoming, auth, nil, false)
	if err != nil {
		if auth.OAuth {
			return fmt.Errorf("请确认登录账号与邮箱一致且已启用 IMAP · %w", err)
		}
		return fmt.Errorf("收信登录失败，请检查服务是否开启和授权码是否正确 · %w", err)
	}
	_, err = im.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	im.Close()
	if err != nil {
		return fmt.Errorf("已登录，但无法打开收件箱 · %w", err)
	}
	sc, err := smtpclient.Client(c).Login(ctx, p.Outgoing, out)
	if err != nil {
		if auth.OAuth {
			return fmt.Errorf("请确认已允许 SMTP AUTH · %w", err)
		}
		return fmt.Errorf("发信登录失败，请检查 SMTP 服务或手动设置发信凭证 · %w", err)
	}
	sc.Close()
	return nil
}

// AddPreset writes both keys before publishing either record. The two
// credentials can subsequently be rotated independently.
func (s Store) AddPreset(ctx context.Context, cfg Config, address, name, secret string, verify func(context.Context, account.Preset, string) error) (Config, error) {
	p, ok := account.LookupPreset(address)
	if !ok {
		return cfg, errors.New("未识别邮箱，请手动设置")
	}
	email := p.Outgoing.Username
	if p.BrowserOnly {
		return cfg, errors.New("请使用浏览器授权登录")
	}
	if strings.TrimSpace(secret) == "" {
		return cfg, errors.New("请填写授权码或应用专用密码")
	}
	for _, old := range cfg.Accounts {
		if strings.EqualFold(old.Email, email) {
			return cfg, errors.New("此邮箱已添加，请在账号管理中编辑邮箱或添加发件身份")
		}
	}
	password := secret
	if file, ok := s.Secrets.(*vault.FileSecrets); ok {
		var err error
		password, err = file.ResolvePassword(secret)
		if err != nil {
			return cfg, err
		}
	}
	if err := verify(ctx, p, password); err != nil {
		return cfg, err
	}
	if err := ctx.Err(); err != nil {
		return cfg, err
	}
	return s.PutAccount(cfg, account.Account{Email: email, Name: strings.TrimSpace(name), Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: p.ServerSaves}, secret, secret)
}
