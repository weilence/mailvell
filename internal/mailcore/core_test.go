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
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	account := Account{Name: "163", Email: "me@example.org", Incoming: Endpoint{Host: "imap.example.org", Port: "993", Username: "me@example.org", Security: "TLS"}}
	account.Outgoing = Endpoint{Host: "smtp.example.org", Port: "465", Username: account.Email, Security: "TLS"}
	cfg, err := st.PutAccount(Config{}, account, "imap-secret", "primary-secret")
	if err != nil {
		t.Fatal(err)
	}
	id := cfg.Accounts[0].ID
	for _, identity := range []Identity{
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
	if len(loaded.Accounts) != 1 || len(loaded.Identities) != 1 || len(loaded.Senders(loaded.Accounts[0])) != 2 || loaded.Accounts[0].Outgoing.Host != "smtp.example.org" || loaded.Identities[0].Outgoing.Host != "relay.example.net" {
		t.Fatalf("wrong config %+v", loaded)
	}
	raw, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("secret")) || !json.Valid(raw) {
		t.Fatal("secrets leaked or invalid config")
	}
	if sec[IdentitySecret(id)] != "primary-secret" || sec[AccountSecret(id)] != "imap-secret" || sec[IdentitySecret(loaded.Identities[0].ID)] != "smtp-secret" {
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

func TestPreviewText(t *testing.T) {
	body := "\n\n2026-12-14 09:30  June <june@example.org> 写道：\n> 引用内容\n\n  这是   新内容。 \n\n第二段\t内容\n"
	if got := PreviewText(body); got != "这是 新内容。 第二段 内容" {
		t.Fatalf("unexpected preview %q", got)
	}
	long := PreviewText(strings.Repeat("长", 200))
	if r := []rune(long); len(r) != 141 || !strings.HasSuffix(long, "…") {
		t.Fatalf("preview was not limited: %d runes", len(r))
	}
}

func TestHTMLText(t *testing.T) {
	got := HTMLText("<html><head><title>Invisible</title></head><body><p>Hello</p><script>danger</script><img src='https://example.net/pixel'><p>World</p></body></html>")
	if strings.Contains(got, "danger") || strings.Contains(got, "Invisible") || !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
		t.Fatalf("unexpected preview %q", got)
	}
}

func (s memorySecrets) Delete(id string) error { delete(s, id); return nil }
func TestMailboxRequiresBothProtocols(t *testing.T) {
	sec := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: sec}
	a := Account{Email: "me@example.org", Incoming: Endpoint{"imap.example.org", "993", "imap-user", "TLS"}}
	if _, err := st.PutAccount(Config{}, a, "in", "out"); err == nil || len(sec) > 0 {
		t.Fatal("missing SMTP accepted")
	}
	a.Outgoing = Endpoint{"smtp.example.org", "587", "smtp-user", "STARTTLS"}
	if _, err := st.PutAccount(Config{}, a, "in", ""); err == nil || len(sec) > 0 {
		t.Fatal("missing SMTP secret accepted")
	}
	cfg, err := st.PutAccount(Config{}, a, "in", "out")
	if err != nil {
		t.Fatal(err)
	}
	a = cfg.Accounts[0]
	cfg, err = st.AddIdentity(cfg, Identity{AccountID: a.ID, Email: "additional@example.org", Outgoing: a.Outgoing}, "extra")
	if err != nil {
		t.Fatal(err)
	}
	alias := cfg.Identities[0]
	changed := a
	changed.Outgoing.Host = "new.example.org"
	if _, err = st.PutAccount(cfg, changed, "", ""); err == nil {
		t.Fatal("redirected saved password")
	}
	next, err := st.PutAccount(cfg, changed, "", "new")
	if err != nil {
		t.Fatal(err)
	}
	got := next.Accounts[0]
	if got.ID != a.ID || sec[got.secretKey()] != "in" || sec[got.DefaultSender().secretKey()] != "new" || sec[alias.secretKey()] != "extra" || len(sec) != 3 || next.Identities[0] != alias {
		t.Fatal("credential or identity isolation failed")
	}
}
