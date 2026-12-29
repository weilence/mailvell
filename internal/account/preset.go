package account

import (
	"errors"
	"strings"

	"github.com/weilence/mailvell/internal/account/oauth"
)

type Preset struct {
	Browser            oauth.Provider
	BrowserOnly        bool
	Provider, Hint     string
	Incoming, Outgoing Endpoint
	ServerSaves        bool
}

// LookupPreset is offline. Match whole domains only, never infer a
// credential destination from an arbitrary address or an MX record.
func LookupPreset(address string) (Preset, bool) {
	address = strings.TrimSpace(address)
	if ValidateEmail(address) != nil {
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
		oauth, err := OAuthPreset(oauth.Outlook, email)
		oauth.Hint = "请使用 Outlook.com 登录。"
		return oauth, err == nil
	case "gmail.com", "googlemail.com":
		p.Browser = oauth.Google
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

// OAuthPreset also supports custom domains when the user explicitly chooses
// Google Workspace or Microsoft 365. Never derive a token destination from MX.
func OAuthPreset(p oauth.Provider, email string) (Preset, error) {
	return OAuthPresetFor(p, p.DefaultProtocol(), email)
}

func OAuthPresetFor(p oauth.Provider, protocol Protocol, email string) (Preset, error) {
	if !p.Supports(protocol) {
		return Preset{}, errors.New("服务商不支持此连接方式")
	}
	if ValidateEmail(email) != nil || strings.ContainsAny(email, "\r\n\x01") {
		return Preset{}, errors.New("请先填写完整的邮箱地址")
	}
	preset := Preset{
		Browser: p, BrowserOnly: true,
		Incoming:    Endpoint{Host: "outlook.office365.com", Port: "993", Security: "TLS", Username: email},
		Outgoing:    Endpoint{Host: "smtp.office365.com", Port: "587", Security: "STARTTLS", Username: email},
		ServerSaves: true,
	}
	switch p {
	case oauth.Google:
		if protocol == IMAP {
			preset.Provider = "Google"
			preset.Incoming.Host = "imap.gmail.com"
			preset.Outgoing.Host = "smtp.gmail.com"
			return preset, nil
		}
		return Preset{Provider: "Google", Browser: p, BrowserOnly: true, ServerSaves: true}, nil
	case oauth.Outlook:
		preset.Provider = "Outlook.com"
		preset.Outgoing.Host = "smtp-mail.outlook.com"
	case oauth.Microsoft365:
		preset.Provider = "Microsoft 365"
	default:
		return Preset{}, errors.New("不支持的邮箱授权服务")
	}
	if protocol == Graph {
		preset.Incoming, preset.Outgoing = Endpoint{}, Endpoint{}
	}
	return preset, nil
}

// UpgradeProvider only offers password replacement for matching default
// servers. A custom SMTP relay must not be silently replaced.
func (a Account) UpgradeProvider() oauth.Provider {
	if a.ID == "" || a.Grant.ID != "" {
		return ""
	}
	for _, provider := range []oauth.Provider{oauth.Google, oauth.Outlook, oauth.Microsoft365} {
		p, err := OAuthPresetFor(provider, IMAP, a.Email)
		if err != nil || a.Incoming != p.Incoming {
			continue
		}
		if provider == oauth.Google && a.Outgoing.Security == "TLS" {
			p.Outgoing.Security = "TLS"
			p.Outgoing.Port = "465"
		}
		if a.Outgoing == p.Outgoing {
			return provider
		}
	}
	return ""
}
