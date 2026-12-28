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

// ThreadHeaders stores the normalized References IDs alongside the summary.
type ThreadHeaders struct {
	References string
	Fetched    bool
}

func summaryFetchOptions() *imap.FetchOptions {
	return &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{threadSection()},
	}
}

func threadSection() *imap.FetchItemBodySection {
	return &imap.FetchItemBodySection{
		Specifier: imap.PartSpecifierHeader, HeaderFields: []string{"References"}, Peek: true,
	}
}

var referenceID = regexp.MustCompile(`<([^<>\s]+)>`)

func threadHeadersFromFetch(m *imapclient.FetchMessageBuffer) ThreadHeaders {
	raw := m.FindBodySection(threadSection())
	headers, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	out := ThreadHeaders{Fetched: true}
	if err == nil {
		var refs []string
		for _, value := range headers.Values("References") {
			for _, match := range referenceID.FindAllStringSubmatch(value, -1) {
				refs = append(refs, match[1])
			}
		}
		out.References = strings.Join(refs, " ")
	}
	return out
}
