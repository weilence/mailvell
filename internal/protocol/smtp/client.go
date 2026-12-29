package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
)

type Client protocol.Connection

func (c Client) submit(ctx context.Context, i account.Identity, data []byte, to []string) error {
	ep := i.Outgoing
	if err := ep.Validate(); err != nil {
		return err
	}
	secret, err := protocol.Connection(c).Credentials(ctx, i.Grant, ep, false, i.SecretKey())
	if err != nil {
		return err
	}
	sc, err := c.Login(ctx, ep, secret)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err = sc.Mail(i.Email); err != nil {
		return err
	}
	for _, r := range to {
		if err = sc.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := sc.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(data); err != nil {
		sc.Close()
		return err
	}
	if err = w.Close(); err != nil {
		var reject *textproto.Error
		if !errors.As(err, &reject) {
			return fmt.Errorf("SMTP 接受状态未知，请核对后再重试: %w", err)
		}
		return err
	}
	_ = sc.Quit() // DATA success is acceptance; don't report failure if QUIT fails.
	return nil
}

// Deliver submits once and returns an archive copy only after acceptance.
func (c Client) Deliver(ctx context.Context, a account.Account, i account.Identity, d mailmodel.Draft) (protocol.Delivery, error) {
	if a.ID == "" || i.AccountID != a.ID {
		return protocol.Delivery{}, errors.New("identity mailbox mismatch")
	}
	raw, to, err := codec.BuildMessage(i, d)
	if err != nil {
		return protocol.Delivery{}, err
	}
	if err = c.submit(ctx, i, raw, to); err != nil {
		return protocol.Delivery{}, err
	}
	if i.ServerSaves {
		return protocol.Delivery{Accepted: true}, nil
	}
	if d.Bcc != "" {
		raw = append([]byte("Bcc: "+d.Bcc+"\r\n"), raw...)
	}
	return protocol.Delivery{Accepted: true, Raw: raw}, nil
}

func (c Client) Login(ctx context.Context, ep account.Endpoint, credential protocol.Login) (*smtp.Client, error) {
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", ep.Address())
	if err != nil {
		return nil, err
	}
	conn = protocol.Guard(ctx, conn)
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	conn.SetDeadline(time.Now().Add(90 * time.Second))
	tlsCfg := &tls.Config{RootCAs: c.Roots, ServerName: ep.Host, MinVersion: tls.VersionTLS12}
	if ep.Security == "TLS" {
		tc := tls.Client(conn, tlsCfg)
		if err = tc.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		conn = tc
	}
	sc, err := smtp.NewClient(conn, ep.Host)
	if err != nil {
		return nil, err
	}

	if ep.Security == "STARTTLS" {
		if err = sc.StartTLS(tlsCfg); err != nil {
			return nil, fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if credential.OAuth {
		if err = sc.Auth(smtpOAuth{protocol.XOAUTH2{User: ep.Username, Token: credential.Secret}}); err != nil {
			return nil, fmt.Errorf("%w: SMTP 授权失败，请检查权限或重新授权", protocol.ErrAuthFailed)
		}
		ok = true
		return sc, nil
	}
	secret := credential.Secret
	var auth smtp.Auth = smtp.PlainAuth("", ep.Username, secret, ep.Host)
	_, methods := sc.Extension("AUTH")
	methods = " " + strings.ToUpper(methods) + " "
	if !strings.Contains(methods, " PLAIN ") && strings.Contains(methods, " LOGIN ") {
		auth = &loginAuth{user: ep.Username, password: secret}
	}
	if err = sc.Auth(auth); err != nil {
		return nil, err
	}

	ok = true
	return sc, nil
}

// Some submission servers offer LOGIN only. Never send credentials
// before TLS, or more than the username and password challenges.
type loginAuth struct {
	user, password string
	step           int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("SMTP LOGIN requires TLS")
	}
	return "LOGIN", nil, nil
}
func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected SMTP LOGIN challenge")
}

type smtpOAuth struct{ protocol.XOAUTH2 }

func (x smtpOAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("OAuth 发信需要 TLS")
	}
	return x.XOAUTH2.Start()
}
func (x smtpOAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}
