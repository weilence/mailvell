package mailcore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

type Preset struct {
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
	case "gmail.com", "googlemail.com":
		p.Provider = "Gmail"
		host = "gmail.com"
		p.ServerSaves = true
		p.Hint = "请使用 Google 账号的应用专用密码。若账号不允许生成应用密码，当前无法快速添加。"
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
func (c Client) VerifyPreset(ctx context.Context, p Preset, secret string, send bool) error {
	if err := p.Incoming.Validate(); err != nil {
		return err
	}
	if send {
		if err := p.Outgoing.Validate(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	im, err := c.loginIMAP(ctx, p.Incoming, secret)
	if err != nil {
		return fmt.Errorf("收信登录失败，请检查服务是否开启和授权码是否正确 · %w", err)
	}
	_, err = im.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	im.Close()
	if err != nil {
		return fmt.Errorf("已登录，但无法打开收件箱 · %w", err)
	}
	if send {
		sc, err := c.loginSMTP(ctx, p.Outgoing, secret)
		if err != nil {
			return fmt.Errorf("发信登录失败，可取消添加发件身份后重试 · %w", err)
		}
		sc.Close()
	}
	return nil
}

// AddPreset writes both keys before publishing either record. The two
// credentials can subsequently be rotated independently.
func (s Store) AddPreset(ctx context.Context, cfg Config, address, name, secret string, send bool, verify func(context.Context, Preset, string, bool) error) (Config, error) {
	p, ok := LookupPreset(address)
	if !ok {
		return cfg, errors.New("未识别邮箱，请手动设置")
	}
	email := p.Outgoing.Username
	if strings.TrimSpace(secret) == "" {
		return cfg, errors.New("请填写授权码或应用专用密码")
	}
	for _, old := range cfg.Accounts {
		if strings.EqualFold(old.Email, email) {
			return cfg, errors.New("此邮箱已添加，请在账户设置中编辑或添加发件身份")
		}
	}
	if err := verify(ctx, p, secret, send); err != nil {
		return cfg, err
	}
	if err := ctx.Err(); err != nil {
		return cfg, err
	}
	name = strings.TrimSpace(name)
	a := Account{ID: NewID(), Email: email, Name: name, Incoming: p.Incoming}
	if a.Name == "" {
		a.Name = email
	}
	next := cfg
	next.Accounts = append(slices.Clone(cfg.Accounts), a)
	if !send {
		return s.commit(cfg, next, a.secretKey(), "", secret)
	}
	i := Identity{ID: NewID(), AccountID: a.ID, Email: email, Name: name, Outgoing: p.Outgoing, ServerSaves: p.ServerSaves}
	next.Identities = append(slices.Clone(cfg.Identities), i)
	if err := s.Secrets.Set(a.secretKey(), secret); err != nil {
		return cfg, err
	}
	result, err := s.commit(cfg, next, i.secretKey(), "", secret)
	if err != nil {
		return cfg, errors.Join(err, s.Secrets.Delete(a.secretKey()))
	}
	return result, nil
}
