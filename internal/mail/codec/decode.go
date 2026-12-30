package codec

import (
	"bytes"
	"errors"
	"io"
	"strings"

	_ "github.com/emersion/go-message/charset" // Register MIME charset decoders for all message parts.
	messagemail "github.com/emersion/go-message/mail"
	"github.com/weilence/mailvell/internal/mail"
	"golang.org/x/net/html"
)

func DecodeMessage(s mail.Summary, raw []byte) (mail.Message, error) {
	m := mail.Message{Summary: s}
	if len(raw) == 0 || len(raw) > mail.MaxMessageSize {
		return m, errors.New("invalid message size")
	}
	var err error
	m.Body, m.HTML, m.InlineImages, m.Attachments, err = parseBody(raw)
	return m, err
}

func parseBody(raw []byte) (string, string, map[string][]byte, []mail.Attachment, error) {
	r, err := messagemail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return "", "", nil, nil, err
	}
	defer r.Close()
	var plain, rich, markup []string
	inline := make(map[string][]byte)
	var attachments []mail.Attachment
	for {
		part, e := r.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return "", "", nil, nil, e
		}
		// Some senders explicitly mark encapsulated messages as inline.
		if h, ok := part.Header.(*messagemail.InlineHeader); ok {
			typ, _, _ := h.ContentType()
			if typ == "message/rfc822" || typ == "message/global" {
				part.Header = &messagemail.AttachmentHeader{Header: h.Header}
			}
		}
		switch h := part.Header.(type) {
		case *messagemail.InlineHeader:
			typ, _, _ := h.ContentType()
			if typ != "text/plain" && typ != "text/html" {
				if strings.HasPrefix(typ, "image/") {
					cid := strings.Trim(strings.TrimSpace(h.Get("Content-ID")), "<>")
					if cid != "" {
						data, err := io.ReadAll(io.LimitReader(part.Body, mail.MaxMessageSize))
						if err != nil {
							return "", "", nil, nil, err
						}
						inline[cid] = data
					}
				}
				continue
			}
			b, e := io.ReadAll(io.LimitReader(part.Body, mail.MaxMessageSize))
			if e != nil {
				return "", "", nil, nil, e
			}
			if typ == "text/plain" {
				plain = append(plain, string(b))
			} else {
				rich = append(rich, HTMLText(string(b)))
				markup = append(markup, string(b))
			}
		case *messagemail.AttachmentHeader:
			n, _ := h.Filename()
			data, e := io.ReadAll(io.LimitReader(part.Body, mail.MaxMessageSize))
			if e != nil {
				return "", "", nil, nil, e
			}
			cid := strings.Trim(strings.TrimSpace(h.Get("Content-ID")), "<>")
			if cid != "" {
				inline[cid] = data
			}
			typ, _, _ := h.ContentType()
			message := isMessageAttachment(typ, n, data)
			if message && !strings.HasSuffix(strings.ToLower(n), ".eml") {
				n = "attachment.eml"
			}
			if n == "" {
				n = "attachment.bin"
			}
			attachments = append(attachments, mail.Attachment{Name: n, Data: data, ContentID: cid, IsMessage: message})
		}
	}
	if len(plain) > 0 {
		return strings.Join(plain, "\n\n"), strings.Join(markup, "\n\n"), inline, attachments, nil
	}
	return strings.Join(rich, "\n\n"), strings.Join(markup, "\n\n"), inline, attachments, nil
}

// HTMLText extracts a safe plain-text preview. It never executes or loads anything.
func HTMLText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var out strings.Builder
	skip := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(out.String())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			t := z.Token()
			tag := strings.ToLower(t.Data)
			if tag == "script" || tag == "style" || tag == "head" {
				if t.Type == html.StartTagToken {
					skip++
				} else if t.Type == html.EndTagToken && skip > 0 {
					skip--
				}
			}
			if skip == 0 && (tag == "p" || tag == "br" || tag == "div" || tag == "li" || tag == "tr") {
				out.WriteString("\n")
			}
		case html.TextToken:
			if skip == 0 {
				out.WriteString(z.Token().Data)
			}
		}
	}
}

// A generic binary part needs stronger evidence than a declared email.
// Bound header sniffing and leave the original bytes untouched for saving.
func isMessageAttachment(typ, name string, data []byte) bool {
	if typ == "message/rfc822" || typ == "message/global" {
		return true
	}
	named := strings.HasSuffix(strings.ToLower(name), ".eml")
	if !named && typ != "application/octet-stream" {
		return false
	}
	prefix := data[:min(len(data), 64<<10)]
	if !bytes.Contains(prefix, []byte("\r\n\r\n")) && !bytes.Contains(prefix, []byte("\n\n")) {
		return false
	}
	h := ParseHeaders(prefix)
	return h.From != "" && (named || (!h.Date.IsZero() && h.MessageID != ""))
}
