package mailcore

import (
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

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

func headersFromFetch(m *imapclient.FetchMessageBuffer) mail.HeaderUpdate {
	return codec.ParseHeaders(m.FindBodySection(headerSection()))
}
