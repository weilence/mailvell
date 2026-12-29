package mail

import (
	"mime"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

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

var listAddressParser = &mail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: charset.NewReaderLabel}}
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
		a, err := listAddressParser.Parse(raw)
		if err != nil || a.Name != "" || !strings.Contains(a.Address, "@") {
			continue
		}
		return a.Address
	}
	return ""
}
