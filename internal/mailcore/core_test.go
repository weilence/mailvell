package mailcore

import (
	"bytes"
	"encoding/json"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memorySecrets map[string]string

func (s memorySecrets) Get(id string) (string, error) { return s[id], nil }
func (s memorySecrets) Set(id, v string) error        { s[id] = v; return nil }
func TestIndependentIdentities(t *testing.T) {
	sec := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "accounts.json"), Secrets: sec}
	account := Account{Name: "163", Email: "me@example.org", Incoming: Endpoint{Host: "imap.example.org", Port: "993", Username: "me@example.org", Security: "TLS"}}
	cfg, err := st.AddAccount(Config{}, account, "imap-secret")
	if err != nil {
		t.Fatal(err)
	}
	id := cfg.Accounts[0].ID
	for _, identity := range []Identity{
		{AccountID: id, Email: "me@example.org", Outgoing: Endpoint{Host: "smtp.example.org", Port: "465", Username: "me@example.org", Security: "TLS"}},
		{AccountID: id, Email: "me@example.net", Outgoing: Endpoint{Host: "relay.example.net", Port: "587", Username: "ldap-user", Security: "STARTTLS"}},
	} {
		cfg, err = st.AddIdentity(cfg, identity, "smtp-secret")
		if err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Accounts) != 1 || len(loaded.Identities) != 2 || loaded.Identities[1].Outgoing.Host != "relay.example.net" {
		t.Fatalf("wrong config %+v", loaded)
	}
	raw, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("secret")) || !json.Valid(raw) {
		t.Fatal("secrets leaked or invalid config")
	}
	if sec[AccountSecret(id)] != "imap-secret" || sec[IdentitySecret(loaded.Identities[1].ID)] != "smtp-secret" {
		t.Fatal("credential separation invalid")
	}
}

func TestBuildMessage(t *testing.T) {
	i := Identity{Name: "Wei", Email: "me@example.net"}
	d := Draft{To: "alice@example.org", Cc: "Bob <bob@example.org>", Bcc: "private@example.net", Subject: "测试", Body: "Hello", InReplyTo: "original@example.net"}
	raw, recipients, err := BuildMessage(i, d)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(recipients) != 3 || msg.Header.Get("Bcc") != "" || msg.Header.Get("From") != "\"Wei\" <me@example.net>" || msg.Header.Get("In-Reply-To") != "<original@example.net>" {
		t.Fatalf("wrong envelope: %v %v", recipients, msg.Header)
	}
	d.Subject = "test\r\nBcc: victim@example.org"
	if _, _, err = BuildMessage(i, d); err == nil {
		t.Fatal("header injection accepted")
	}
}

func TestHTMLText(t *testing.T) {
	got := HTMLText("<html><head><title>Invisible</title></head><body><p>Hello</p><script>danger</script><img src='https://example.net/pixel'><p>World</p></body></html>")
	if strings.Contains(got, "danger") || strings.Contains(got, "Invisible") || !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
		t.Fatalf("unexpected preview %q", got)
	}
}

func (s memorySecrets) Delete(id string) error { delete(s, id); return nil }
