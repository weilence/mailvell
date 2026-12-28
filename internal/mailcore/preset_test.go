package mailcore

import (
	"context"
	"errors"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

type failSMTP struct{ memorySecrets }

func (s failSMTP) Set(k, v string) error {
	if strings.HasPrefix(k, "smtp:") {
		return errors.New("keyring full")
	}
	return s.memorySecrets.Set(k, v)
}
func TestAddPreset(t *testing.T) {
	sec := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	ctx := t.Context()
	checks := 0
	verify := func(_ context.Context, p Preset, secret string) error {
		checks++
		if secret != "synthetic" {
			return errors.New("rejected")
		}
		if p.Outgoing.Host != "smtp.163.com" {
			t.Fatal(p)
		}
		return nil
	}
	add := func() (Config, error) {
		return st.AddPreset(ctx, Config{}, "test@163.com", "Test", "synthetic", verify)
	}
	if _, err := st.AddPreset(ctx, Config{}, "test@163.com", "", "wrong", verify); err == nil || len(sec) != 0 {
		t.Fatal("failed login persisted")
	}
	st.Secrets = failSMTP{sec}
	if _, err := add(); err == nil || len(sec) != 0 {
		t.Fatal("failed second key persisted")
	}
	if _, err := os.Stat(st.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected file", err)
	}
	st.Secrets = sec
	path := st.Path
	st.Path = filepath.Dir(path)
	if _, err := add(); err == nil || len(sec) != 0 {
		t.Fatal("failed save persisted")
	}
	st.Path = path
	cfg, err := add()
	if err != nil || len(cfg.Accounts) != 1 || len(cfg.Identities) != 0 {
		t.Fatal(cfg, err)
	}
	a, i := cfg.Accounts[0], cfg.Accounts[0].DefaultSender()
	if a.ID != i.AccountID || a.ID != i.ID || a.Incoming.Host != "imap.163.com" || i.Name != "Test" || sec[a.secretKey()] != "synthetic" || sec[i.secretKey()] != "synthetic" {
		t.Fatal(cfg)
	}
	before := checks
	if _, err := st.AddPreset(ctx, cfg, "TEST@163.COM", "", "synthetic", verify); err == nil || checks != before {
		t.Fatal("duplicate login")
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "synthetic") {
		t.Fatal("invalid credential storage", err)
	}
}

func TestSMTPLoginAuth(t *testing.T) {
	a := loginAuth{user: "test", password: "code"}
	if _, _, err := a.Start(&smtp.ServerInfo{}); err == nil {
		t.Fatal("cleartext login")
	}
	if method, _, err := a.Start(&smtp.ServerInfo{TLS: true}); err != nil || method != "LOGIN" {
		t.Fatal(err)
	}
	for _, want := range []string{"test", "code"} {
		if got, err := a.Next(nil, true); err != nil || string(got) != want {
			t.Fatal("wrong response")
		}
	}
	if _, err := a.Next(nil, true); err == nil {
		t.Fatal("extra challenge")
	}
}
