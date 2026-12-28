package mailcore

import (
	"bufio"
	"bytes"
	"net/textproto"
	"regexp"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// ThreadHeaders records the References chain from the standard mail headers.
// Complete distinguishes a successful fetch of all three threading headers
// from older cached summaries that only contain References.
type ThreadHeaders struct {
	References string
	Complete   bool
}

// ThreadHeaderUpdate carries the IDs into the existing summary fields.
type ThreadHeaderUpdate struct {
	MessageID string
	Parent    string
	Thread    ThreadHeaders
}

func (s *Summary) ApplyThreadHeaders(update ThreadHeaderUpdate) {
	if !update.Thread.Complete {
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
}

func summaryFetchOptions() *imap.FetchOptions {
	return &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{threadSection()},
	}
}

func threadSection() *imap.FetchItemBodySection {
	return &imap.FetchItemBodySection{
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"Message-ID", "In-Reply-To", "References"}, Peek: true,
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

func threadHeadersFromFetch(m *imapclient.FetchMessageBuffer) ThreadHeaderUpdate {
	return parseThreadHeaders(m.FindBodySection(threadSection()))
}

func parseThreadHeaders(raw []byte) ThreadHeaderUpdate {
	headers, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil {
		return ThreadHeaderUpdate{}
	}
	out := ThreadHeaderUpdate{Thread: ThreadHeaders{Complete: true}}
	if ids := headerIDs(headers, "Message-ID"); len(ids) > 0 {
		out.MessageID = ids[0]
	}
	if ids := headerIDs(headers, "In-Reply-To"); len(ids) > 0 {
		out.Parent = ids[0]
	}
	out.Thread.References = strings.Join(headerIDs(headers, "References"), " ")
	return out
}
