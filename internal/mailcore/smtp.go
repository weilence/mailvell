package mailcore

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

func (c Client) submit(ctx context.Context, i account.Identity, data []byte, to []string) error {
	ep := i.Outgoing
	if err := ep.Validate(); err != nil {
		return err
	}
	secret, err := c.credentials(ctx, i.Grant, ep, false, i.SecretKey())
	if err != nil {
		return err
	}
	sc, err := c.loginSMTP(ctx, ep, secret)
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

type Delivery struct {
	Accepted bool
	Raw      []byte
}

func (c Client) Send(ctx context.Context, a account.Account, i account.Identity, d mailmodel.Draft) (Delivery, error) {
	delivery, err := c.Deliver(ctx, a, i, d)
	if err != nil || len(delivery.Raw) == 0 {
		return delivery, err
	}
	return delivery, c.ArchiveSent(ctx, a, i, delivery.Raw)
}

// Deliver submits once and returns an archive copy only after acceptance.
func (c Client) smtpDeliver(ctx context.Context, a account.Account, i account.Identity, d mailmodel.Draft) (Delivery, error) {
	if a.ID == "" || i.AccountID != a.ID {
		return Delivery{}, errors.New("identity mailbox mismatch")
	}
	raw, to, err := codec.BuildMessage(i, d)
	if err != nil {
		return Delivery{}, err
	}
	if err = c.submit(ctx, i, raw, to); err != nil {
		return Delivery{}, err
	}
	if i.ServerSaves {
		return Delivery{Accepted: true}, nil
	}
	if d.Bcc != "" {
		raw = append([]byte("Bcc: "+d.Bcc+"\r\n"), raw...)
	}
	return Delivery{true, raw}, nil
}

func (c Client) ArchiveSent(ctx context.Context, a account.Account, i account.Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, false)
}

// SaveSent retries only the archive step. A lost APPEND response may
// mean the first copy already exists.
func (c Client) SaveSent(ctx context.Context, a account.Account, i account.Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, true)
}
func (c Client) appendSent(ctx context.Context, a account.Account, i account.Identity, raw []byte, retry bool) error {
	if a.ID == "" || i.AccountID != a.ID {
		return errors.New("identity mailbox mismatch")
	}
	folder := i.SentFolder
	if folder == "" {
		fs, err := c.Folders(ctx, a)
		if err != nil {
			return err
		}
		folder = Special(fs, "sent")
		if folder == "" {
			return errors.New("找不到已发送文件夹")
		}
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	if retry {
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		id := msg.Header.Get("Message-ID")
		if id == "" {
			return errors.New("missing sent message ID")
		}
		if _, err = cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		matches, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: id}}}, nil).Wait()
		if err != nil {
			return err
		}
		if len(matches.AllUIDs()) > 0 {
			return nil
		}
	}
	cmd := cl.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	_, err = cmd.Write(raw)
	closeErr := cmd.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = cmd.Wait()
	return err
}

func (c Client) loginSMTP(ctx context.Context, ep account.Endpoint, credential login) (*smtp.Client, error) {
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", ep.Address())
	if err != nil {
		return nil, err
	}
	conn = guard(ctx, conn)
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
	if credential.oauth {
		if err = sc.Auth(smtpOAuth{xoauth2{ep.Username, credential.secret}}); err != nil {
			return nil, fmt.Errorf("%w: SMTP 授权失败，请检查权限或重新授权", ErrAuthFailed)
		}
		ok = true
		return sc, nil
	}
	secret := credential.secret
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
