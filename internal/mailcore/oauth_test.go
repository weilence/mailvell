package mailcore

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestOAuthMailboxStorage(t *testing.T) {
	keys := testutil.Secrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	const email = "mail@example.org"
	p, err := OAuthPreset(mailauth.Google, email)
	if err != nil {
		t.Fatal(err)
	}
	ac := Account{Email: email, Incoming: p.Incoming, Outgoing: p.Outgoing, Grant: mailauth.Grant{Provider: mailauth.Google, ID: NewID()}}
	cfg, err := st.putAccount(Config{}, ac, "", "", "synthetic-refresh")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(st.Path)
	if err != nil || strings.Contains(string(raw), "synthetic-refresh") {
		t.Fatal("credential persisted outside keyring")
	}
	cfg, err = st.Load()
	if err != nil {
		t.Fatal(err)
	}
	ac = cfg.Accounts[0]
	if ac.DefaultSender().Grant != ac.Grant || len(keys) != 1 || keys[ac.Grant.Key()] != "synthetic-refresh" {
		t.Fatal("missing shared grant")
	}
	ac.Name = "Updated"
	cfg, err = st.PutAccount(cfg, ac, "", "")
	if err != nil {
		t.Fatal(err)
	}
	old := ac.Grant
	ac.Grant.ID = NewID()
	bad := Store{Path: t.TempDir(), Secrets: keys}
	if _, err = bad.putAccount(cfg, ac, "", "", "replacement"); err == nil || len(keys) != 1 || keys[old.Key()] == "" {
		t.Fatal("failed save affected existing credentials")
	}
	cfg, err = st.putAccount(cfg, ac, "", "", "replacement")
	if err != nil || len(keys) != 1 || keys[ac.Grant.Key()] != "replacement" {
		t.Fatal("failed rotation", err)
	}
	cfg, err = st.PutIdentity(cfg, Identity{AccountID: ac.ID, Email: "alias@example.org", Outgoing: Endpoint{Host: "smtp.example.org", Port: "465", Security: "TLS", Username: "alias@example.org"}}, "alias-password")
	if err != nil || cfg.Identities[0].Grant.ID != "" || len(keys) != 2 {
		t.Fatal("independent SMTP identity lost", err)
	}
	ac.Outgoing.Host = "untrusted.example.org"
	if _, err = st.PutAccount(cfg, ac, "", ""); err == nil {
		t.Fatal("allowed changing OAuth server")
	}
	if _, err = (Client{}).credentials(t.Context(), ac.Grant, ac.Outgoing, false, ""); err == nil {
		t.Fatal("allowed token to leave provider")
	}
}

func TestSwitchGoogleProtocols(t *testing.T) {
	keys := testutil.Secrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "accounts.json"), Secrets: keys}
	a := Account{Email: "test@example.org"}
	cfg := Config{}
	for _, protocol := range []Protocol{Gmail, IMAP, Gmail} {
		p, err := OAuthPresetFor(mailauth.Google, protocol, a.Email)
		if err != nil {
			t.Fatal(err)
		}
		oldID := a.ID
		previous := a.Grant
		a.Incoming, a.Outgoing = p.Incoming, p.Outgoing
		a.Grant = mailauth.Grant{Provider: mailauth.Google, Protocol: protocol, ID: NewID()}
		if oldID != "" {
			if _, err := st.PutAccount(cfg, a, "", ""); err == nil {
				t.Fatal("changed protocol without authorization")
			}
		}
		cfg, err = st.putAccount(cfg, a, "", "", "new-refresh")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err = st.Load()
		if err != nil || len(cfg.Accounts) != 1 {
			t.Fatal(err)
		}
		a = cfg.Accounts[0]
		if a.Protocol() != protocol || (oldID != "" && oldID != a.ID) || len(keys) != 1 || keys[previous.Key()] != "" || a.DefaultSender().Grant != a.Grant {
			t.Fatal("protocol or credential mismatch")
		}
		if protocol == IMAP {
			if a.Incoming.Address() != "imap.gmail.com:993" || a.Outgoing.Address() != "smtp.gmail.com:587" || a.Outgoing.Security != "STARTTLS" {
				t.Fatal("wrong Google servers")
			}
			if _, err := (Client{}).credentials(t.Context(), previous, a.Incoming, true, ""); err == nil {
				t.Fatal("API grant accepted for IMAP")
			}
		}
	}
	if _, err := OAuthPresetFor(mailauth.Outlook, Gmail, a.Email); err == nil {
		t.Fatal("incompatible provider")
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

func TestXOAUTH2Wire(t *testing.T) {
	cfg, roots := testutil.TLS()
	client := Client{Roots: roots}
	auth := login{secret: "test-access", oauth: true}
	const user = "test@example.org"
	payload := base64.StdEncoding.EncodeToString([]byte("user=" + user + "\x01auth=Bearer test-access\x01\x01"))
	for _, protocol := range []string{"IMAP", "SMTP"} {
		t.Run(protocol, func(t *testing.T) {
			l, ep := listen(t, user)
			if protocol == "SMTP" {
				ep.Security = "STARTTLS"
			}
			done := make(chan bool, 1)
			go func() {
				ok := false
				defer func() { done <- ok }()
				c, err := l.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(4 * time.Second))
				r := textproto.NewReader(bufio.NewReader(c))
				if protocol == "SMTP" {
					fmt.Fprint(c, "220 local\r\n")
					if line, _ := r.ReadLine(); !strings.HasPrefix(line, "EHLO") {
						return
					}
					fmt.Fprint(c, "250-local\r\n250 STARTTLS\r\n")
					if line, _ := r.ReadLine(); line != "STARTTLS" {
						return
					}
					fmt.Fprint(c, "220 ready\r\n")
				}
				c = tls.Server(c, cfg)
				r = textproto.NewReader(bufio.NewReader(c))
				if protocol == "SMTP" {
					if line, _ := r.ReadLine(); !strings.HasPrefix(line, "EHLO") {
						return
					}
					fmt.Fprint(c, "250-local\r\n250 AUTH PLAIN LOGIN XOAUTH2\r\n")
					if line, _ := r.ReadLine(); line != "AUTH XOAUTH2 "+payload {
						return
					}
					fmt.Fprint(c, "235 OK\r\n")
				} else {
					fmt.Fprint(c, "* OK [CAPABILITY IMAP4rev1 AUTH=XOAUTH2 SASL-IR] ready\r\n")
					line, _ := r.ReadLine()
					tag, cmd, _ := strings.Cut(line, " ")
					if cmd != "AUTHENTICATE XOAUTH2 "+payload {
						return
					}
					fmt.Fprintf(c, "%s OK [CAPABILITY IMAP4rev1] authenticated\r\n", tag)
				}
				ok = true
			}()
			if protocol == "SMTP" {
				sc, err := client.loginSMTP(t.Context(), ep, auth)
				if err != nil {
					t.Fatal(err)
				}
				sc.Close()
			} else {
				im, err := client.loginIMAP(t.Context(), ep, auth, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				im.Close()
			}
			if !<-done {
				t.Fatal("invalid SASL exchange")
			}
		})
	}
}

func TestOAuthUpgradeFromGmailPassword(t *testing.T) {
	keys := testutil.Secrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: keys}
	const email = "synthetic@gmail.com"
	p, _ := LookupPreset(email)
	cfg, err := st.PutAccount(Config{}, Account{Email: email, Incoming: p.Incoming, Outgoing: p.Outgoing}, "pw1", "pw2")
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Accounts[0]
	if a.UpgradeProvider() != mailauth.Google {
		t.Fatal("missing upgrade")
	}
	p, _ = OAuthPreset(mailauth.Google, email)
	a.Incoming, a.Outgoing = p.Incoming, p.Outgoing
	a.Grant = mailauth.Grant{Provider: mailauth.Google, ID: NewID()}
	cfg, err = st.putAccount(cfg, a, "", "", "newgrant")
	if err != nil || len(keys) != 1 || keys[a.Grant.Key()] != "newgrant" || cfg.Accounts[0].ID != a.ID {
		t.Fatal("upgrade did not replace both credentials", err)
	}
}

func listen(t *testing.T, user string) (net.Listener, Endpoint) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	host, port, _ := net.SplitHostPort(l.Addr().String())
	return l, Endpoint{Host: host, Port: port, Username: user, Security: "TLS"}
}
