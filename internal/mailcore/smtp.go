package mailcore

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

type Attachment struct {
	Name      string
	Data      []byte
	ContentID string `json:"-"`
}

type Draft struct {
	RemoteThread                                      string
	Attachments                                       []Attachment
	To, Cc, Bcc, Subject, Body, InReplyTo, References string
}

func BuildMessage(i Identity, d Draft) ([]byte, []string, error) {
	if err := validateEmail(i.Email); err != nil {
		return nil, nil, err
	}
	var recipients []string
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", (&mail.Address{Name: i.Name, Address: i.Email}).String())
	for _, field := range []struct{ name, value string }{{"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		if strings.ContainsAny(field.value, "\r\n") {
			return nil, nil, errors.New("invalid recipient header")
		}
		if strings.TrimSpace(field.value) == "" {
			continue
		}
		as, err := mail.ParseAddressList(field.value)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", field.name, err)
		}
		var display []string
		for _, a := range as {
			recipients = append(recipients, a.Address)
			display = append(display, a.String())
		}
		if field.name != "Bcc" {
			fmt.Fprintf(&b, "%s: %s\r\n", field.name, strings.Join(display, ", "))
		}
	}
	if len(recipients) == 0 {
		return nil, nil, errors.New("at least one recipient required")
	}
	if strings.ContainsAny(d.Subject, "\r\n") {
		return nil, nil, errors.New("invalid subject")
	}
	domain := i.Email[strings.LastIndexByte(i.Email, '@')+1:]
	fmt.Fprintf(&b, "Subject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n", mime.QEncoding.Encode("UTF-8", d.Subject), time.Now().Format(time.RFC1123Z), NewID(), domain)
	if d.InReplyTo != "" {
		id := strings.Trim(d.InReplyTo, "<>")
		if strings.ContainsAny(id, "<>\r\n \t") {
			return nil, nil, errors.New("invalid reply reference")
		}
		fmt.Fprintf(&b, "In-Reply-To: <%s>\r\n", id)
		if strings.ContainsAny(d.References, "\r\n") {
			return nil, nil, errors.New("invalid reply references")
		}
		chain := strings.Fields(d.References)
		for j, ref := range chain {
			chain[j] = strings.Trim(ref, "<>")
			if chain[j] == "" || strings.ContainsAny(chain[j], "<>\r\n \t") {
				return nil, nil, errors.New("invalid reply references")
			}
		}
		if len(chain) == 0 || chain[len(chain)-1] != id {
			chain = append(chain, id)
		}
		b.WriteString("References:")
		column := len("References:")
		for _, ref := range chain {
			token := " <" + ref + ">"
			if column+len(token) > 78 {
				b.WriteString("\r\n")
				column = 0
			}
			b.WriteString(token)
			column += len(token)
		}
		b.WriteString("\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	var multi *multipart.Writer
	var body bytes.Buffer
	if len(d.Attachments) > 0 {
		multi = multipart.NewWriter(&b)
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", multi.Boundary())
	} else {
		b.WriteString("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	}
	q := quotedprintable.NewWriter(&body)
	if _, err := q.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(d.Body, "\r\n", "\n"), "\n", "\r\n"))); err != nil {
		return nil, nil, err
	}
	if err := q.Close(); err != nil {
		return nil, nil, err
	}
	if multi == nil {
		b.Write(body.Bytes())
	} else {
		p, err := multi.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=UTF-8"}, "Content-Transfer-Encoding": {"quoted-printable"}})
		if err != nil {
			return nil, nil, err
		}
		p.Write(body.Bytes())
		for _, a := range d.Attachments {
			if strings.ContainsAny(a.Name, "\r\n") {
				return nil, nil, errors.New("invalid filename")
			}
			p, err = multi.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}, "Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": a.Name})}, "Content-Transfer-Encoding": {"base64"}})
			if err != nil {
				return nil, nil, err
			}
			for data := a.Data; len(data) > 0; {
				n := min(57, len(data))
				fmt.Fprintf(p, "%s\r\n", base64.StdEncoding.EncodeToString(data[:n]))
				data = data[n:]
			}
		}
		multi.Close()
	}
	if b.Len() > MaxMessageSize {
		return nil, nil, errors.New("encoded message exceeds 25 MiB")
	}
	return b.Bytes(), recipients, nil
}

func (c Client) submit(ctx context.Context, i Identity, data []byte, to []string) error {
	ep := i.Outgoing
	if err := ep.Validate(); err != nil {
		return err
	}
	secret, err := c.credentials(ctx, i.Grant, ep, false, i.secretKey())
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

func (c Client) Send(ctx context.Context, a Account, i Identity, d Draft) (Delivery, error) {
	delivery, err := c.Deliver(ctx, a, i, d)
	if err != nil || len(delivery.Raw) == 0 {
		return delivery, err
	}
	return delivery, c.ArchiveSent(ctx, a, i, delivery.Raw)
}

// Deliver submits once and returns an archive copy only after acceptance.
func (c Client) smtpDeliver(ctx context.Context, a Account, i Identity, d Draft) (Delivery, error) {
	if a.ID == "" || i.AccountID != a.ID {
		return Delivery{}, errors.New("identity mailbox mismatch")
	}
	raw, to, err := BuildMessage(i, d)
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

func (c Client) ArchiveSent(ctx context.Context, a Account, i Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, false)
}

// SaveSent retries only the archive step. A lost APPEND response may
// mean the first copy already exists.
func (c Client) SaveSent(ctx context.Context, a Account, i Identity, raw []byte) error {
	return c.Backend(a).Archive(ctx, i, raw, true)
}
func (c Client) appendSent(ctx context.Context, a Account, i Identity, raw []byte, retry bool) error {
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

func (c Client) loginSMTP(ctx context.Context, ep Endpoint, credential login) (*smtp.Client, error) {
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
