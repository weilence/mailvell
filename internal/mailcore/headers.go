package mailcore

import (
	"bufio"
	"bytes"
	"mime"
	"net/mail"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"golang.org/x/net/html/charset"
)

// ThreadHeaders records the References chain from the standard mail headers.
type ThreadHeaders struct {
	References string
}

// MessageHeaders contains optional structured headers that have no IMAP Envelope field.
// All fields are comparable so a summary can remain an immutable value.
type MessageHeaders struct {
	Sender, ResentFrom, ResentSender, ResentTo                                    string
	ListID, ListPost, ListHelp, ListArchive, ListUnsubscribe, ListUnsubscribePost string
	AutoSubmitted                                                                 string
	Complete                                                                      bool
}

// HeaderUpdate is the result of one standard HEADER.FIELDS fetch.
type HeaderUpdate struct {
	MessageID, Parent              string
	From, To, Cc, ReplyTo, Subject string
	SubjectPresent, ReplyToPresent bool
	Date                           time.Time
	Thread                         ThreadHeaders
	Headers                        MessageHeaders
}

func (s *Summary) ApplyHeaders(update HeaderUpdate) {
	if !update.Headers.Complete {
		return
	}
	// A server may omit a field from HEADER.FIELDS even when ENVELOPE
	// contains a valid value. Preserve the envelope value as a fallback.
	if update.MessageID != "" {
		s.MessageID = update.MessageID
	}
	if update.Parent != "" {
		s.Parent = update.Parent
	}
	s.Thread = update.Thread
	s.Headers = update.Headers
	if update.From != "" {
		s.From = update.From
		// Preserve the actual Reply-To semantics, not a synthetic envelope value
		// which may be a doubly quoted copy of From.
		if !update.ReplyToPresent {
			s.ReplyTo = update.From
		}
	}
	if update.To != "" {
		s.To = update.To
	}
	if update.Cc != "" {
		s.Cc = update.Cc
	}
	if update.ReplyTo != "" {
		s.ReplyTo = update.ReplyTo
	}
	if update.SubjectPresent {
		s.Subject = update.Subject
	}
	if !update.Date.IsZero() {
		s.Date = update.Date
	}
}

func summaryFetchOptions() *imap.FetchOptions {
	return &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{headerSection()},
	}
}

func headerSection() *imap.FetchItemBodySection {
	return &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"Message-ID", "In-Reply-To", "References", "From", "Sender", "To", "Cc", "Reply-To", "Subject", "Date", "Resent-From", "Resent-Sender", "Resent-To", "List-Id", "List-Post", "List-Help", "List-Archive", "List-Unsubscribe", "List-Unsubscribe-Post", "Auto-Submitted"}, Peek: true,
	}
}

var referenceID = regexp.MustCompile(`<([^<>\s]+)>`)

func headerIDs(headers textproto.MIMEHeader, name string) []string {
	var ids []string
	for _, value := range headers.Values(name) {
		for _, match := range referenceID.FindAllStringSubmatch(value, -1) {
			id := match[1]
			// A reference must contain both sides of an RFC 5322 message ID.
			if at := strings.LastIndexByte(id, '@'); at <= 0 || at == len(id)-1 {
				continue
			}
			ids = append(ids, id)
		}
	}
	return ids
}

func headersFromFetch(m *imapclient.FetchMessageBuffer) HeaderUpdate {
	return parseHeaders(m.FindBodySection(headerSection()))
}

func parseHeaders(raw []byte) HeaderUpdate {
	headers, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil {
		return HeaderUpdate{}
	}
	out := HeaderUpdate{Headers: MessageHeaders{Complete: true}}
	if ids := headerIDs(headers, "Message-ID"); len(ids) > 0 {
		out.MessageID = ids[0]
	}
	if ids := headerIDs(headers, "In-Reply-To"); len(ids) > 0 {
		out.Parent = ids[0]
	}
	out.Thread.References = strings.Join(headerIDs(headers, "References"), " ")
	out.From = parseAddressHeader(headers.Get("From"))
	out.To = parseAddressHeader(headers.Get("To"))
	out.Cc = parseAddressHeader(headers.Get("Cc"))
	out.ReplyToPresent = len(headers.Values("Reply-To")) > 0
	out.ReplyTo = parseAddressHeader(headers.Get("Reply-To"))
	out.Headers.Sender = parseAddressHeader(headers.Get("Sender"))
	out.Headers.ResentFrom = parseAddressHeader(headers.Get("Resent-From"))
	out.Headers.ResentSender = parseAddressHeader(headers.Get("Resent-Sender"))
	out.Headers.ResentTo = parseAddressHeader(headers.Get("Resent-To"))
	if len(headers.Values("Subject")) > 0 {
		subject, err := wordDecoder.DecodeHeader(headers.Get("Subject"))
		if err == nil {
			out.Subject, out.SubjectPresent = subject, true
		}
	}
	out.Date, _ = mail.ParseDate(headers.Get("Date"))
	out.Headers.ListID = headers.Get("List-Id")
	out.Headers.ListPost = headers.Get("List-Post")
	out.Headers.ListHelp = headers.Get("List-Help")
	out.Headers.ListArchive = headers.Get("List-Archive")
	out.Headers.ListUnsubscribe = headers.Get("List-Unsubscribe")
	out.Headers.ListUnsubscribePost = headers.Get("List-Unsubscribe-Post")
	out.Headers.AutoSubmitted = headers.Get("Auto-Submitted")
	return out
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
var addressParser = &mail.AddressParser{WordDecoder: wordDecoder}

func parseAddressHeader(value string) string {
	addresses, err := addressParser.ParseList(value)
	if err != nil {
		return ""
	}
	out := make([]string, 0, len(addresses))
	for _, a := range addresses {
		out = append(out, a.String())
	}
	return strings.Join(out, ", ")
}

// AddressDisplay renders names as human-readable text rather than RFC 5322
// wire syntax. Quoted names remain intact; only syntactic quoting is decoded.
func AddressDisplay(value string, showAddress bool) string {
	addresses, err := addressParser.ParseList(value)
	if err != nil {
		return value
	}
	out := make([]string, 0, len(addresses))
	for _, a := range addresses {
		if a.Name == "" {
			out = append(out, a.Address)
		} else if showAddress {
			out = append(out, a.Name+" <"+a.Address+">")
		} else {
			out = append(out, a.Name)
		}
	}
	return strings.Join(out, ", ")
}

// AddressParts distinguishes a single display name from its mailbox.
// Multiple or malformed addresses stay as one safe display string.
func AddressParts(value string) (name, address string) {
	list, err := addressParser.ParseList(value)
	if err != nil || len(list) != 1 {
		return AddressDisplay(value, true), ""
	}
	a := list[0]
	if a.Name == "" || a.Name == a.Address {
		return a.Address, ""
	}
	return a.Name, a.Address
}

var listURL = regexp.MustCompile(`<([^<>]+)>`)

// ListPostAddress returns only an explicitly specified mailto recipient.
// Ignore query fields (including subject, cc, bcc and body), web URLs and NO.
// Clicking Reply to list opens a draft; it does not contact the list.
func (h MessageHeaders) ListPostAddress() string {
	if strings.EqualFold(strings.TrimSpace(h.ListPost), "NO") {
		return ""
	}
	for _, match := range listURL.FindAllStringSubmatch(h.ListPost, -1) {
		u, err := url.Parse(strings.TrimSpace(match[1]))
		if err != nil || !strings.EqualFold(u.Scheme, "mailto") {
			continue
		}
		raw, err := url.PathUnescape(u.Opaque)
		if err != nil || strings.ContainsAny(raw, "\r\n\t") {
			continue
		}
		a, err := addressParser.Parse(raw)
		if err != nil || a.Name != "" || !strings.Contains(a.Address, "@") {
			continue
		}
		return a.Address
	}
	return ""
}
