package mailcore

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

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

func smtpSink(t *testing.T, cfg *tls.Config, start bool, password string) (Endpoint, <-chan string) {
	l, ep := listen(t, "relay")
	if start {
		ep.Security = "STARTTLS"
	} else {
		l = tls.NewListener(l, cfg)
	}
	got := make(chan string, 1)
	go func() {
		defer close(got)
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		r := textproto.NewReader(bufio.NewReader(c))
		fmt.Fprint(c, "220 localhost\r\n")
		for {
			line, e := r.ReadLine()
			if e != nil {
				return
			}
			if start {
				switch {
				case strings.HasPrefix(line, "EHLO"):
					fmt.Fprint(c, "250-localhost\r\n250 STARTTLS\r\n")
				case line == "STARTTLS":
					fmt.Fprint(c, "220 ready\r\n")
					c = tls.Server(c, cfg)
					r = textproto.NewReader(bufio.NewReader(c))
					start = false
				default:
					return
				}
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO"):
				fmt.Fprint(c, "250-localhost\r\n250 AUTH PLAIN\r\n")
			case line == "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00relay\x00"+password)):
				fmt.Fprint(c, "235 OK\r\n")
			case strings.HasPrefix(line, "MAIL FROM:<alias@example.net>"), strings.HasPrefix(line, "RCPT TO:"):
				fmt.Fprint(c, "250 OK\r\n")
			case line == "DATA":
				fmt.Fprint(c, "354 go\r\n")
				raw, e := r.ReadDotBytes()
				if e != nil {
					return
				}
				got <- string(raw)
				fmt.Fprint(c, "250 accepted\r\n")
				return // close before QUIT
			default:
				fmt.Fprint(c, "550 unexpected\r\n")
				return
			}
		}
	}()
	return ep, got
}

func TestLocalDelivery(t *testing.T) {
	t.Run("TLS", func(t *testing.T) { localDelivery(t, false) })
	t.Run("STARTTLS", func(t *testing.T) { localDelivery(t, true) })
}

func localDelivery(t *testing.T, start bool) {
	cap := imap.CapMove
	if start {
		cap = imap.CapUIDPlus
	}
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	cfg := &tls.Config{Certificates: cert.TLS.Certificates}
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("inbox", "in")
	for _, name := range []string{"INBOX", "Sent", "Archive", "Trash"} {
		if err := u.Create(name, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	server := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, TLSConfig: cfg, Caps: imap.CapSet{imap.CapIMAP4rev1: {}, cap: {}}})
	l, ep := listen(t, "inbox")
	defer server.Close()
	if start {
		ep.Security = "STARTTLS"
	} else {
		l = tls.NewListener(l, cfg)
	}
	go server.Serve(l)
	a := Account{ID: "a", Email: "inbox@example.org", Incoming: ep}
	i := Identity{ID: "b", AccountID: a.ID, Email: "alias@example.net"}
	c := Client{Secrets: memorySecrets{IdentitySecret(i.ID): "out", AccountSecret(a.ID): "in"}, Roots: roots}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	probe, transmitted := smtpSink(t, cfg, start, "in")
	p := Preset{Incoming: ep, Outgoing: probe}
	if err := c.VerifyPreset(ctx, p, "in"); err != nil {
		t.Fatal(err)
	}
	if _, sent := <-transmitted; sent {
		t.Fatal("login probe sent a message")
	}
	if err := c.VerifyPreset(ctx, Preset{Incoming: ep}, "in"); err == nil {
		t.Fatal(err)
	}
	badSMTP, _ := smtpSink(t, cfg, start, "other")
	p.Outgoing = badSMTP
	if err := c.VerifyPreset(ctx, p, "in"); err == nil || !strings.Contains(err.Error(), "发信登录失败") {
		t.Fatal("expected SMTP failure", err)
	}
	d := Draft{To: "one@example.org", Bcc: "private@example.org", Subject: "测试", Body: "example", Attachments: []Attachment{{"文件.dat", bytes.Repeat([]byte{42}, 123)}}}
	for _, folder := range []string{"", "missing"} {
		out, got := smtpSink(t, cfg, start, "out")
		i.Outgoing = out
		i.SentFolder = folder
		res, err := c.Send(ctx, a, i, d)
		if !res.Accepted || (err != nil) != (folder != "") {
			t.Fatalf("folder %q accepted=%v err=%v", folder, res.Accepted, err)
		}
		wire := <-got
		if strings.Contains(wire, "private@") || !strings.Contains(wire, "alias@example.net") || !bytes.Contains(res.Raw, []byte("Bcc: private@")) {
			t.Fatal("incorrect SMTP or archive headers")
		}
		if folder == "" {
			if err = c.SaveSent(ctx, a, i, res.Raw); err != nil {
				t.Fatal(err)
			}
		}
		if folder != "" {
			i.SentFolder = "Sent"
			if err = c.SaveSent(ctx, a, i, res.Raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := c.List(ctx, a, "Sent", 0, 100)
	if err != nil || len(list) != 2 || !list[0].Seen {
		t.Fatal(list, err)
	}
	s := list[0]
	bad := s
	bad.Validity++
	if _, err = c.Read(ctx, a, "Sent", bad); err == nil {
		t.Fatal("stale read")
	}
	if err = c.Move(ctx, a, "Sent", bad, "Trash"); err == nil {
		t.Fatal("stale move")
	}
	if err = c.SetSeen(ctx, a, "Sent", s, false); err != nil {
		t.Fatal(err)
	}
	list, err = c.List(ctx, a, "Sent", 0, 1)
	if err != nil || len(list) != 1 || list[0].Seen {
		t.Fatal(list, err)
	}
	m, err := c.Read(ctx, a, "Sent", list[0])
	if err != nil || m.Body != "example" || len(m.Attachments) != 1 || m.Attachments[0].Name != "文件.dat" || !bytes.Equal(m.Attachments[0].Data, d.Attachments[0].Data) {
		t.Fatal(m, err)
	}
	list, err = c.List(ctx, a, "Sent", 0, 1)
	if err != nil || len(list) != 1 || list[0].Seen {
		t.Fatal("reading body changed the seen flag", list, err)
	}
	if err = c.SetSeen(ctx, a, "Sent", list[0], true); err != nil {
		t.Fatal(err)
	}
	if err = c.Move(ctx, a, "Sent", s, "Archive"); err != nil {
		t.Fatal(err)
	}
	list, err = c.List(ctx, a, "Archive", 0, 1)
	if err != nil || len(list) != 1 || !list[0].Seen {
		t.Fatal(list, err)
	}
}

func TestIncrementalSync(t *testing.T) {
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("user", "secret")
	for _, folder := range []string{"INBOX", "Archive"} {
		if err := u.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	for j := 0; j < 3; j++ {
		raw := fmt.Sprintf("From: sender%d@example.org\r\nSubject: Mail %d\r\nContent-Type: text/plain\r\n\r\nBody %d", j, j, j)
		if _, err := u.Append("INBOX", strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go srv.Serve(ln)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	a := Account{ID: "a", Email: "user@example.org", Incoming: Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	c := Client{Secrets: memorySecrets{AccountSecret(a.ID): "secret"}, Roots: roots}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	items, err := c.List(ctx, a, "INBOX", 0, 100)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	state := SyncState{Validity: items[0].Validity, UIDs: []imap.UID{items[2].UID, items[1].UID, items[0].UID}}
	changes, err := c.Sync(ctx, a, "INBOX", state, 100)
	if err != nil || changes.Full || len(changes.Added) != 0 || len(changes.Removed) != 0 || changes.More || len(changes.Existing) != 3 {
		t.Fatalf("unchanged mailbox reported changes: %+v %v", changes, err)
	}
	for uid, seen := range changes.Existing {
		if seen {
			t.Fatalf("unchanged message %d reported seen", uid)
		}
	}

	// Read one message in another client, move another and add a new one.
	if err = c.SetSeen(ctx, a, "INBOX", items[1], true); err != nil {
		t.Fatal(err)
	}
	if err = c.Move(ctx, a, "INBOX", items[2], "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err = u.Append("INBOX", strings.NewReader("From: new@example.org\r\nSubject: Fresh\r\nContent-Type: text/plain\r\n\r\nNew body"), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	changes, err = c.Sync(ctx, a, "INBOX", state, 100)
	if err != nil || changes.Full || len(changes.Added) != 1 || len(changes.Removed) != 1 {
		t.Fatalf("incremental changes: %+v %v", changes, err)
	}
	added := changes.Added[0]
	if added.Subject != "Fresh" || added.Seen || !strings.Contains(added.From, "new@example.org") || len(changes.Existing) != 2 {
		t.Fatalf("wrong added message: %+v %+v", added, changes.Existing)
	}
	if seen, ok := changes.Existing[items[1].UID]; !ok || !seen {
		t.Fatalf("flag change missing: %+v", changes.Existing)
	}
	if seen, ok := changes.Existing[items[0].UID]; !ok || seen {
		t.Fatalf("unchanged flag missing: %+v", changes.Existing)
	}
	if changes.Removed[0] != items[2].UID {
		t.Fatalf("removed UID: %+v", changes.Removed)
	}
	if changes.More {
		t.Fatal("complete cache reported older messages")
	}

	// A cache holding only the newest message still knows older mail exists.
	partial, err := c.Sync(ctx, a, "INBOX", SyncState{Validity: state.Validity, UIDs: []imap.UID{added.UID}}, 100)
	if err != nil || partial.Full || len(partial.Added) != 0 || !partial.More {
		t.Fatalf("partial cache: %+v %v", partial, err)
	}

	// A changed UIDVALIDITY and a burst larger than the limit require a full
	// page refresh instead of an incremental update.
	if full, err := c.Sync(ctx, a, "INBOX", SyncState{Validity: state.Validity + 1, UIDs: state.UIDs}, 100); err != nil || !full.Full {
		t.Fatalf("validity change: %+v %v", full, err)
	}
	for j := 0; j < 2; j++ {
		raw := fmt.Sprintf("From: burst%d@example.org\r\nSubject: Burst %d\r\nContent-Type: text/plain\r\n\r\nBurst", j, j)
		if _, err := u.Append("INBOX", strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	next := state
	next.UIDs = []imap.UID{items[1].UID, items[0].UID, added.UID}
	if full, err := c.Sync(ctx, a, "INBOX", next, 1); err != nil || !full.Full {
		t.Fatalf("burst over limit: %+v %v", full, err)
	}
	if burst, err := c.Sync(ctx, a, "INBOX", next, 2); err != nil || burst.Full || len(burst.Added) != 2 || len(burst.Removed) != 0 {
		t.Fatalf("burst within limit: %+v %v", burst, err)
	}
}

func TestCancelGreeting(t *testing.T) {
	l, ep := listen(t, "u")
	ep.Security = "STARTTLS"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := (Client{Secrets: memorySecrets{}}).Folders(ctx, Account{Incoming: ep}); done <- err }()
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked waiting for greeting")
	}
}

func TestCredentialRollback(t *testing.T) {
	sec := memorySecrets{}
	st := Store{Path: filepath.Join(t.TempDir(), "existing"), Secrets: sec}
	st.Path = filepath.Dir(st.Path)
	ep := Endpoint{"localhost", "993", "user", "TLS"}
	cfg, err := st.PutAccount(Config{}, Account{Email: "me@example.org", Incoming: ep, Outgoing: ep}, "in", "password")
	if err == nil || len(cfg.Accounts) != 0 || len(sec) != 0 {
		t.Fatal("account rollback failed")
	}
	cfg.Accounts = []Account{{ID: "one"}}
	cfg, err = st.AddIdentity(cfg, Identity{AccountID: "one", Email: "me@example.net", Outgoing: ep}, "password")
	if err == nil || len(cfg.Identities) != 0 || len(sec) != 0 {
		t.Fatal("identity rollback failed")
	}
}

func TestRotate(t *testing.T) {
	sec := memorySecrets{}
	dir := t.TempDir()
	st := Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: sec}
	ep := Endpoint{"localhost", "993", "user", "TLS"}
	cfg, err := st.PutAccount(Config{}, Account{Email: "me@example.org", Incoming: ep, Outgoing: ep}, "old", "smtp")
	if err != nil {
		t.Fatal(err)
	}
	ac := cfg.Accounts[0]
	st.Path = dir
	if _, err = st.PutAccount(cfg, ac, "new", ""); err == nil || sec[ac.secretKey()] != "old" || len(sec) != 2 {
		t.Fatal("old secret lost")
	}
	st.Path = filepath.Join(dir, "mailboxes.json")
	next, err := st.PutAccount(cfg, ac, "new", "")
	if err != nil || next.Accounts[0].ID != ac.ID || len(sec) != 2 || sec[next.Accounts[0].secretKey()] != "new" {
		t.Fatal("rotation failed", err)
	}
}
