package protocol

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mailauth"
)

// Connection holds the dependencies shared by the mailbox transports.
type Connection struct {
	IDs     RemoteIDs
	OAuth   *mailauth.Manager
	Secrets account.SecretStore
	Roots   *x509.CertPool
}

type Login struct {
	Secret string
	OAuth  bool
}

func (c Connection) Credentials(ctx context.Context, g mailauth.Grant, ep account.Endpoint, incoming bool, key string) (Login, error) {
	if g.Backend() != account.IMAP {
		return Login{}, errors.New("Google 授权仅用于 Gmail API")
	}
	if g == (mailauth.Grant{}) {
		secret, err := c.Secrets.Get(key)
		return Login{Secret: secret}, err
	}
	p, err := account.OAuthPresetFor(g.Provider, account.IMAP, ep.Username)
	if err != nil || (incoming && p.Incoming != ep) || (!incoming && p.Outgoing != ep) {
		return Login{}, errors.New("授权服务器与服务商不匹配")
	}
	access, err := c.OAuth.Access(ctx, g)
	return Login{Secret: access, OAuth: true}, err
}

type XOAUTH2 struct{ User, Token string }

func (x XOAUTH2) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + x.User + "\x01auth=Bearer " + x.Token + "\x01\x01"), nil
}

// Gmail sends a JSON challenge on failure. Acknowledge it without echoing it.
func (x XOAUTH2) Next([]byte) ([]byte, error) { return []byte{}, nil }

// The IMAP library manages its own deadlines. Closing the transport also
// interrupts greeting, STARTTLS and commands blocked waiting for a reply.
type guarded struct {
	net.Conn
	cancel context.CancelFunc
	stop   func() bool
}

func (g *guarded) Close() error { g.stop(); g.cancel(); return g.Conn.Close() }
func Guard(ctx context.Context, c net.Conn) net.Conn {
	return guardConn(ctx, c, 90*time.Second)
}

func GuardLifetime(ctx context.Context, c net.Conn) net.Conn {
	return guardConn(ctx, c, 0)
}

func guardConn(ctx context.Context, c net.Conn, timeout time.Duration) net.Conn {
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	return &guarded{c, cancel, context.AfterFunc(ctx, func() { c.Close() })}
}
