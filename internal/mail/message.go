package mail

import "time"

// LocalID is a compact mailbox row identifier. IMAP UIDs fit directly.
type LocalID uint32

const MaxMessageSize = 25 << 20

type Summary struct {
	IMAP                                              *IMAPLocation `json:",omitempty"`
	Labels                                            string        // space-separated opaque label IDs, never display names
	GraphFolder                                       string        `json:",omitempty"` // Exactly one parent for Microsoft Graph.
	RemoteID, RemoteThread                            string
	ReceivedAt                                        int64
	Cached                                            bool   `json:"-"`
	Preview                                           string `json:"-"`
	HasAttachments                                    bool   `json:"-"`
	UID                                               LocalID
	Validity                                          uint32
	Parent, To, Cc, Subject, From, ReplyTo, MessageID string
	Thread                                            ThreadHeaders
	Headers                                           MessageHeaders
	Date                                              time.Time
	Seen                                              bool
	Size                                              int64
}

type Message struct {
	BodyHash            string `json:"-"`
	RemoteImagesAllowed bool
	Raw                 []byte
	Summary             Summary
	Body                string
	HTML                string
	InlineImages        map[string][]byte
	Attachments         []Attachment
}

type Attachment struct {
	Name      string
	Data      []byte
	ContentID string `json:"-"`
	IsMessage bool   `json:"-"`
}

type Draft struct {
	RemoteThread                                      string
	Attachments                                       []Attachment
	To, Cc, Bcc, Subject, Body, InReplyTo, References string
}

// IMAPLocation is the real, read-only source of a projected message.
// Local keys must never be sent as IMAP UIDs.
type IMAPLocation struct {
	Folder   string
	Validity uint32
	UID      LocalID
	Views    []string
}

// Source resolves a projected Gmail view to the IMAP mailbox and UID used for reads.
func (s Summary) Source(folder string) (string, Summary) {
	if p := s.IMAP; p != nil {
		folder, s.Validity, s.UID = p.Folder, p.Validity, p.UID
	}
	return folder, s
}
