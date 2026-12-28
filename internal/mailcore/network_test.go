package mailcore

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"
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
