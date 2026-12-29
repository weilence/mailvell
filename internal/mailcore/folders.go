package mailcore

import (
	"context"
	"net/mail"
	"sort"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// FolderStatus is the mailbox metadata returned by STATUS or LIST-STATUS.
// UIDNEXT alone is not sufficient to prove flags unchanged; callers must also
// require a reliable UIDVALIDITY and nonzero HIGHESTMODSEQ as appropriate.
type FolderStatus struct {
	Validity      uint32
	UIDNext       imap.UID
	NumMessages   uint32
	NumUnseen     uint32
	HighestModSeq uint64
}

func folderStatusFromData(data *imap.StatusData) FolderStatus {
	var status FolderStatus
	if data == nil {
		return status
	}
	status.Validity = data.UIDValidity
	status.UIDNext = data.UIDNext
	status.HighestModSeq = data.HighestModSeq
	if data.NumMessages != nil {
		status.NumMessages = *data.NumMessages
	}
	if data.NumUnseen != nil {
		status.NumUnseen = *data.NumUnseen
	}
	return status
}

// Status issues one STATUS command for a non-selected mailbox. The caller
// must not use it for the currently selected mailbox; selected mailboxes are
// checked with EXAMINE/NOOP/IDLE instead.
func (s *Session) Status(ctx context.Context, folder string) (FolderStatus, error) {
	opts := &imap.StatusOptions{NumMessages: true, UIDNext: true, UIDValidity: true, NumUnseen: true}
	if s.SupportsCondStore() {
		opts.HighestModSeq = true
	}
	var data *imap.StatusData
	err := s.run(ctx, func() error {
		var statusErr error
		data, statusErr = s.client.Status(folder, opts).Wait()
		return statusErr
	})
	if err != nil {
		return FolderStatus{}, err
	}
	return folderStatusFromData(data), nil
}

// SelectReadOnly enters EXAMINE for folder. The session never changes flags
// or expunges messages; callers use it before entering IDLE.
func (s *Session) SelectReadOnly(ctx context.Context, folder string) error {
	return s.run(ctx, func() error {
		_, err := s.examineLocked(folder)
		return err
	})
}

func (s *Session) listPageLocked(sel *imap.SelectData, offset, limit uint32) (FolderPage, error) {
	page := FolderPage{Validity: sel.UIDValidity, UIDNext: sel.UIDNext, HighestModSeq: sel.HighestModSeq}
	if offset >= sel.NumMessages {
		return page, nil
	}
	end := sel.NumMessages - offset
	start := uint32(1)
	if end > limit {
		start = end - limit + 1
	}
	var set imap.SeqSet
	set.AddRange(start, end)
	data, err := s.client.Fetch(set, summaryFetchOptions()).Collect()
	if err != nil {
		return page, err
	}
	page.Items = make([]Summary, 0, len(data))
	for _, m := range data {
		page.Items = append(page.Items, summaryFromFetch(m, sel.UIDValidity))
	}
	sort.SliceStable(page.Items, func(i, j int) bool { return page.Items[i].UID > page.Items[j].UID })
	page.More = sel.NumMessages > offset+uint32(len(page.Items))
	return page, nil
}

// Folders lists selectable folders and optional unseen counts. It never
// selects a mailbox.
func (s *Session) Folders(ctx context.Context) ([]Folder, error) {
	var out []Folder
	err := s.run(ctx, func() error {
		var opts imap.ListOptions
		if s.client.Caps().Has(imap.CapListStatus) {
			opts.ReturnStatus = &imap.StatusOptions{NumUnseen: true}
		}
		data, err := s.client.List("", "*", &opts).Collect()
		if err != nil && opts.ReturnStatus != nil && ctx.Err() == nil {
			data, err = s.client.List("", "*", nil).Collect()
		}
		if err != nil {
			return err
		}
		converted, err := foldersFromList(data)
		if err != nil {
			return err
		}
		out = converted
		return nil
	})
	return out, err
}

// FoldersWithStatus lists selectable folders and, when the server supports
// LIST-STATUS, returns status metadata for every listed mailbox from that one
// command. A rejected RETURN (STATUS ...) falls back once to plain LIST.
func (s *Session) FoldersWithStatus(ctx context.Context) ([]Folder, map[string]FolderStatus, bool, error) {
	var out []Folder
	var statuses map[string]FolderStatus
	combined := false
	err := s.run(ctx, func() error {
		var opts imap.ListOptions
		if s.client.Caps().Has(imap.CapListStatus) {
			opts.ReturnStatus = &imap.StatusOptions{
				NumMessages: true, UIDNext: true, UIDValidity: true, NumUnseen: true,
				HighestModSeq: s.SupportsCondStore(),
			}
		}
		data, err := s.client.List("", "*", &opts).Collect()
		if err != nil && opts.ReturnStatus != nil && ctx.Err() == nil {
			data, err = s.client.List("", "*", nil).Collect()
			opts.ReturnStatus = nil
		}
		if err != nil {
			return err
		}
		converted, err := foldersFromList(data)
		if err != nil {
			return err
		}
		out = converted
		if opts.ReturnStatus != nil {
			combined = true
			statuses = make(map[string]FolderStatus, len(data))
			for _, item := range data {
				if item.Status != nil {
					statuses[item.Mailbox] = folderStatusFromData(item.Status)
				}
			}
		}
		return nil
	})
	return out, statuses, combined, err
}

func foldersFromList(data []*imap.ListData) ([]Folder, error) {
	out := make([]Folder, 0, len(data))
	for _, f := range data {
		v := Folder{Name: f.Mailbox, Selectable: true}
		if f.Status != nil && f.Status.NumUnseen != nil {
			v.CountKnown = true
			v.Unseen = *f.Status.NumUnseen
		}
		for _, attr := range f.Attrs {
			switch strings.ToLower(string(attr)) {
			case "\\noselect":
				v.Selectable = false
			case "\\sent":
				v.Sent = true
			case "\\drafts":
				v.Drafts = true
			case "\\archive":
				v.Archive = true
			case "\\trash":
				v.Trash = true
			}
		}
		if v.Selectable {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if strings.EqualFold(out[i].Name, "INBOX") {
			return !strings.EqualFold(out[j].Name, "INBOX")
		}
		if strings.EqualFold(out[j].Name, "INBOX") {
			return false
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (c Client) Folders(ctx context.Context, a Account) ([]Folder, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.Folders(ctx)
}

func firstAddress(as []imap.Address) string {
	if len(as) == 0 {
		return ""
	}
	a := as[0]
	if a.Host == "" {
		return ""
	}
	return (&mail.Address{Name: a.Name, Address: a.Mailbox + "@" + a.Host}).String()
}

func (c Client) List(ctx context.Context, a Account, folder string, offset, limit uint32) ([]Summary, error) {
	page, err := c.ListPage(ctx, a, folder, offset, limit)
	return page.Items, err
}

// FolderPage is a read-only page plus the mailbox synchronization metadata
// observed when the page was selected.
type FolderPage struct {
	Cursor, NextPage string
	Validity         uint32
	UIDNext          imap.UID
	HighestModSeq    uint64
	Items            []Summary
	More             bool
}

func (s *Session) ListPage(ctx context.Context, folder string, offset, limit uint32) (FolderPage, error) {
	if limit == 0 || limit > 200 {
		limit = 100
	}
	var page FolderPage
	err := s.run(ctx, func() error {
		sel, err := s.examineLocked(folder)
		if err != nil {
			return err
		}
		page, err = s.listPageLocked(sel, offset, limit)
		return err
	})
	return page, err
}

func (c Client) ListPage(ctx context.Context, a Account, folder string, offset, limit uint32) (FolderPage, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return FolderPage{}, err
	}
	defer session.Close()
	return session.Page(ctx, folder, PageRequest{Offset: offset, Limit: limit})
}

func summaryFromFetch(m *imapclient.FetchMessageBuffer, validity uint32) Summary {
	v := Summary{UID: m.UID, Validity: validity, Date: m.InternalDate, Size: m.RFC822Size}
	if m.Envelope != nil {
		v.To = addresses(m.Envelope.To)
		v.Cc = addresses(m.Envelope.Cc)
		if ids := m.Envelope.InReplyTo; len(ids) > 0 {
			v.Parent = ids[0]
		}
		v.Subject = m.Envelope.Subject
		v.From = firstAddress(m.Envelope.From)
		v.ReplyTo = addresses(m.Envelope.ReplyTo)
		if v.ReplyTo == "" {
			v.ReplyTo = v.From
		}
		v.MessageID = m.Envelope.MessageID
		if !m.Envelope.Date.IsZero() {
			v.Date = m.Envelope.Date
		}
	}
	v.ApplyHeaders(headersFromFetch(m))
	v.Seen = flagsSeen(m.Flags)
	return v
}
