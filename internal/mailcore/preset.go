package mailcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailauth"
)

type Preset struct {
	Browser            mailauth.Provider
	BrowserOnly        bool
	Provider, Hint     string
	Incoming, Outgoing Endpoint
	ServerSaves        bool
}

// LookupPreset is offline. Match whole domains only, never infer a
// credential destination from an arbitrary address or an MX record.
func LookupPreset(address string) (Preset, bool) {
	address = strings.TrimSpace(address)
	if validateEmail(address) != nil {
		return Preset{}, false
	}
	at := strings.LastIndexByte(address, '@')
	domain := strings.ToLower(address[at+1:])
	email := address[:at+1] + domain
	p := Preset{Incoming: Endpoint{Port: "993", Security: "TLS", Username: email}, Outgoing: Endpoint{Port: "465", Security: "TLS", Username: email}}
	host := domain
	switch domain {
	case "163.com", "126.com", "yeah.net":
		p.Provider = "网易邮箱"
		p.Hint = "在网易邮箱网页版的设置中开启 IMAP/SMTP 服务，并生成客户端授权码。"
	case "qq.com":
		p.Provider = "QQ 邮箱"
		p.Hint = "在 QQ 邮箱网页版的账户与安全设置中开启 IMAP/SMTP 服务，使用生成的授权码。"
	case "outlook.com", "hotmail.com", "live.com", "msn.com":
		oauth, err := OAuthPreset(mailauth.Outlook, email)
		oauth.Hint = "请使用 Outlook.com 登录，并在网页版设置中开启 IMAP。"
		return oauth, err == nil
	case "gmail.com", "googlemail.com":
		p.Browser = mailauth.Google
		p.Provider = "Gmail"
		host = "gmail.com"
		p.ServerSaves = true
		p.Hint = "选择 IMAP + SMTP 后也可填写应用专用密码。"
	case "icloud.com", "me.com", "mac.com":
		p.Provider = "iCloud 邮箱"
		host = "mail.me.com"
		p.Incoming.Username = email[:at]
		p.Outgoing.Port = "587"
		p.Outgoing.Security = "STARTTLS"
		p.Hint = "请在 Apple 账户的登录与安全性设置中生成 App 专用密码。"
	case "yahoo.com":
		p.Provider = "Yahoo Mail"
		host = "mail.yahoo.com"
		p.Hint = "请在 Yahoo 账户安全设置中生成应用专用密码。"
	default:
		return Preset{}, false
	}
	p.Incoming.Host = "imap." + host
	p.Outgoing.Host = "smtp." + host
	return p, true
}

// LOGIN can succeed even when the provider denies mailbox access.
// EXAMINE opens the inbox read-only without fetching any messages.
func (c Client) VerifyPreset(ctx context.Context, p Preset, secret string) error {
	return c.verifyMailbox(ctx, p, login{secret: secret})
}

func (c Client) verifyMailbox(ctx context.Context, p Preset, auth login) error {
	if err := p.Incoming.Validate(); err != nil {
		return err
	}
	if err := p.Outgoing.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	im, err := c.loginIMAP(ctx, p.Incoming, auth, nil, false)
	if err != nil {
		if auth.oauth {
			return fmt.Errorf("请确认登录账号与邮箱一致且已启用 IMAP · %w", err)
		}
		return fmt.Errorf("收信登录失败，请检查服务是否开启和授权码是否正确 · %w", err)
	}
	_, err = im.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	im.Close()
	if err != nil {
		return fmt.Errorf("已登录，但无法打开收件箱 · %w", err)
	}
	sc, err := c.loginSMTP(ctx, p.Outgoing, auth)
	if err != nil {
		if auth.oauth {
			return fmt.Errorf("请确认已允许 SMTP AUTH · %w", err)
		}
		return fmt.Errorf("发信登录失败，请检查 SMTP 服务或手动设置发信凭证 · %w", err)
	}
	sc.Close()
	return nil
}

// AddPreset writes both keys before publishing either record. The two
// credentials can subsequently be rotated independently.
func (s Store) AddPreset(ctx context.Context, cfg Config, address, name, secret string, verify func(context.Context, Preset, string) error) (Config, error) {
	p, ok := LookupPreset(address)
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
	if err := verify(ctx, p, secret); err != nil {
		return cfg, err
	}
	if err := ctx.Err(); err != nil {
		return cfg, err
	}
	return s.PutAccount(cfg, Account{Email: email, Name: strings.TrimSpace(name), Incoming: p.Incoming, Outgoing: p.Outgoing, ServerSaves: p.ServerSaves}, secret, secret)
}
