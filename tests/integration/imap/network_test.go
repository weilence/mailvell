package imap_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

func listen(t *testing.T, user string) (net.Listener, account.Endpoint) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	host, port, _ := net.SplitHostPort(l.Addr().String())
	return l, account.Endpoint{Host: host, Port: port, Username: user, Security: "TLS"}
}

func TestCancelGreeting(t *testing.T) {
	l, ep := listen(t, "u")
	ep.Security = "STARTTLS"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (mailcore.Client{Secrets: testutil.Secrets{}}).Folders(ctx, account.Account{Incoming: ep})
		done <- err
	}()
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
