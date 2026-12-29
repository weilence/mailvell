package account

import (
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mailauth"
)

func TestPresets(t *testing.T) {
	for _, domain := range []string{"163.com", "126.com", "yeah.net", "qq.com", "gmail.com", "outlook.com", "hotmail.com", "live.com", "msn.com", "yahoo.com", "icloud.com", "me.com", "mac.com"} {
		p, ok := LookupPreset(" Test@" + strings.ToUpper(domain) + " ")
		if !ok || p.Outgoing.Username != "Test@"+domain || p.Incoming.Validate() != nil || p.Outgoing.Validate() != nil {
			t.Fatal(domain, p)
		}
		if p.Incoming.Port != "993" || p.Incoming.Security != "TLS" {
			t.Fatal(p)
		}
		switch domain {
		case "outlook.com", "hotmail.com", "live.com", "msn.com":
			if !p.BrowserOnly || p.Incoming.Host != "outlook.office365.com" || p.Outgoing.Address() != "smtp-mail.outlook.com:587" || p.Outgoing.Security != "STARTTLS" {
				t.Fatal(p)
			}
		case "icloud.com", "me.com", "mac.com":
			if p.Incoming.Username != "Test" || p.Outgoing.Address() != "smtp.mail.me.com:587" || p.Outgoing.Security != "STARTTLS" {
				t.Fatal(p)
			}
		default:
			if p.Outgoing.Port != "465" || p.Outgoing.Security != "TLS" || p.Incoming.Username != p.Outgoing.Username {
				t.Fatal(p)
			}
		}
	}
	for _, s := range []string{"", "163.com", "a@163.com.example.org", "x@example.com", "x@outlook.com.example.org", "x@y@163.com", "a <x@163.com>"} {
		if _, ok := LookupPreset(s); ok {
			t.Fatal(s)
		}
	}
}

func TestOAuthPresets(t *testing.T) {
	google, err := OAuthPreset(mailauth.Google, "user@example.org")
	if err != nil || google.Incoming != (Endpoint{}) || google.Outgoing != (Endpoint{}) || !google.ServerSaves {
		t.Fatal("Google should default to the API", err)
	}
	for provider, hosts := range map[mailauth.Provider][2]string{
		mailauth.Outlook:      {"outlook.office365.com:993", "smtp-mail.outlook.com:587"},
		mailauth.Microsoft365: {"outlook.office365.com:993", "smtp.office365.com:587"},
	} {
		p, err := OAuthPreset(provider, "user@example.org")
		if err != nil || p.Incoming.Address() != hosts[0] || p.Outgoing.Address() != hosts[1] || p.Incoming.Security != "TLS" || p.Outgoing.Security != "STARTTLS" {
			t.Fatal(provider, err)
		}
	}
}
