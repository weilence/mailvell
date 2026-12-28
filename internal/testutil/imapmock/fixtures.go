package imapmock

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/weilence/mailvell/internal/testutil"
)

// Scripted starts the command-recording server with a trusted local certificate.
func Scripted(t testing.TB, opts Options) (*Server, *x509.CertPool) {
	t.Helper()
	cfg, roots := testutil.TLS()
	opts.TLSConfig = cfg
	srv, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv, roots
}

// Memory runs a real IMAP server backed by an isolated in-memory mailbox.
type Memory struct {
	*imapserver.Server
	User  *imapmemserver.User
	Addr  string
	TLS   *tls.Config
	Roots *x509.CertPool
}

func NewMemory(t testing.TB, caps imap.CapSet, startTLS bool, folders ...string) *Memory {
	t.Helper()
	cfg, roots := testutil.TLS()
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("user", "test")
	for _, folder := range folders {
		if err := u.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: caps, TLSConfig: cfg})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if !startTLS {
		ln = tls.NewListener(ln, cfg)
	}
	t.Cleanup(func() { srv.Close(); ln.Close() })
	go srv.Serve(ln)
	return &Memory{Server: srv, User: u, Addr: ln.Addr().String(), TLS: cfg, Roots: roots}
}

func Append(t testing.TB, u *imapmemserver.User, folder, subject, body string) {
	t.Helper()
	raw := fmt.Sprintf("From: sender@example.org\r\nSubject: %s\r\nContent-Type: text/plain\r\n\r\n%s", subject, body)
	if _, err := u.Append(folder, strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}
