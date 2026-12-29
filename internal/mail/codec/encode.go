package codec

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
)

func BuildMessage(i account.Identity, d mailmodel.Draft) ([]byte, []string, error) {
	if err := account.ValidateEmail(i.Email); err != nil {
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
	var messageID [16]byte
	if _, err := rand.Read(messageID[:]); err != nil {
		return nil, nil, err
	}
	fmt.Fprintf(&b, "Subject: %s\r\nDate: %s\r\nMessage-ID: <%x@%s>\r\n", mime.QEncoding.Encode("UTF-8", d.Subject), time.Now().Format(time.RFC1123Z), messageID, domain)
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
	if b.Len() > mailmodel.MaxMessageSize {
		return nil, nil, errors.New("encoded message exceeds 25 MiB")
	}
	return b.Bytes(), recipients, nil
}
