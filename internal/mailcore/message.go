package mailcore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset" // Register MIME charset decoders for all message parts.
	messagemail "github.com/emersion/go-message/mail"
	"golang.org/x/net/html"
)

const MaxMessageSize = 25 << 20

func DecodeMessage(s Summary, raw []byte) (Message, error) {
	m := Message{Summary: s}
	if len(raw) == 0 || len(raw) > MaxMessageSize {
		return m, errors.New("invalid message size")
	}
	var err error
	m.Body, m.HTML, m.InlineImages, m.Attachments, err = parseBody(raw)
	return m, err
}

func (c Client) Read(ctx context.Context, a Account, folder string, s Summary) (Message, error) {
	raw, err := c.PeekRaw(ctx, a, folder, s)
	if err != nil {
		return Message{Summary: s}, err
	}
	v, err := DecodeMessage(s, raw)
	v.Raw = raw
	return v, err
}

// PeekRaw retrieves the original MIME without decoding or marking it read.
func (c Client) imapRaw(ctx context.Context, a Account, folder string, s Summary) ([]byte, error) {
	folder, s = s.source(folder)
	if s.Size > MaxMessageSize {
		return nil, errors.New("message exceeds the 25 MiB preview limit")
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, err
	}
	if s.UID == 0 || s.Validity == 0 || sel.UIDValidity != s.Validity {
		return nil, errors.New("mailbox changed; refresh the message list")
	}
	return fetchRaw(cl, s, MaxMessageSize)
}

func parseBody(raw []byte) (string, string, map[string][]byte, []Attachment, error) {
	r, err := messagemail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return "", "", nil, nil, err
	}
	defer r.Close()
	var plain, rich, markup []string
	inline := make(map[string][]byte)
	var attachments []Attachment
	for {
		part, e := r.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return "", "", nil, nil, e
		}
		switch h := part.Header.(type) {
		case *messagemail.InlineHeader:
			typ, _, _ := h.ContentType()
			if typ != "text/plain" && typ != "text/html" {
				if strings.HasPrefix(typ, "image/") {
					cid := strings.Trim(strings.TrimSpace(h.Get("Content-ID")), "<>")
					if cid != "" {
						data, err := io.ReadAll(io.LimitReader(part.Body, MaxMessageSize))
						if err != nil {
							return "", "", nil, nil, err
						}
						inline[cid] = data
					}
				}
				continue
			}
			b, e := io.ReadAll(io.LimitReader(part.Body, MaxMessageSize))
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
			if n == "" {
				n = "attachment.bin"
			}
			data, e := io.ReadAll(io.LimitReader(part.Body, MaxMessageSize))
			if e != nil {
				return "", "", nil, nil, e
			}
			cid := strings.Trim(strings.TrimSpace(h.Get("Content-ID")), "<>")
			if cid != "" {
				inline[cid] = data
			}
			attachments = append(attachments, Attachment{Name: n, Data: data, ContentID: cid})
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

func addresses(list []imap.Address) string {
	var names []string
	for _, a := range list {
		if v := firstAddress([]imap.Address{a}); v != "" {
			names = append(names, v)
		}
	}
	return strings.Join(names, ", ")
}

func fetchRaw(cl *imapclient.Client, s Summary, limit int64) ([]byte, error) {
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Size: limit + 1}}
	ms, err := cl.Fetch(imap.UIDSetNum(s.UID), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, err
	}
	if len(ms) != 1 || ms[0].UID != s.UID {
		return nil, errors.New("message no longer exists")
	}
	raw := ms[0].FindBodySection(section)
	if len(raw) == 0 || int64(len(raw)) > limit {
		return nil, errors.New("message exceeds preview limit")
	}

	return raw, nil
}

// ReadMessages reads a batch through one read-only folder selection. Delivery
// is per message so one missing or oversized body cannot hide the others.
func (s *Session) ReadMessages(ctx context.Context, folder string, items []Summary, deliver func(Summary, Message, error)) error {
	return s.run(ctx, func() error {
		if len(items) == 0 {
			return nil
		}
		source, _ := items[0].source(folder)
		sel, err := s.examineLocked(source)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			name, ref := item.source(folder)
			if name != source || ref.UID == 0 || ref.Validity == 0 || ref.Validity != sel.UIDValidity {
				return ErrMailboxChanged
			}
			if item.Size > MaxMessageSize {
				deliver(item, Message{}, errors.New("message exceeds the 25 MiB preview limit"))
				continue
			}
			raw, err := fetchRaw(s.client, ref, MaxMessageSize)
			if err != nil {
				deliver(item, Message{}, err)
				continue
			}
			m, err := DecodeMessage(item, raw)
			m.Raw = raw
			deliver(item, m, err)
		}
		return nil
	})
}
