package codec

import (
	"bufio"
	"bytes"
	"mime"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"

	mailmodel "github.com/weilence/mailvell/internal/mail"
	"golang.org/x/net/html/charset"
)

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

// ParseHeaders reads a complete RFC 5322 header block without its body.
func ParseHeaders(raw []byte) mailmodel.HeaderUpdate {
	headers, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil {
		return mailmodel.HeaderUpdate{}
	}
	out := mailmodel.HeaderUpdate{Headers: mailmodel.MessageHeaders{Complete: true}}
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

// AddressList keeps quoted names together. An invalid field is display-only:
// never guess a mailbox from an unparseable header.
func AddressList(value string) []mail.Address {
	if value == "" {
		return nil
	}
	addresses, err := addressParser.ParseList(value)
	if err != nil {
		return []mail.Address{{Name: value}}
	}
	out := make([]mail.Address, 0, len(addresses))
	for _, a := range addresses {
		out = append(out, *a)
	}
	return out
}
