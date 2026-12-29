package gmail

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
)

var headerSpaces = strings.NewReplacer("\r", " ", "\n", " ")

type gmailMessage struct {
	ID, ThreadID, InternalDate string
	SizeEstimate               int64
	LabelIDs                   []string
	Payload                    struct {
		Headers []struct{ Name, Value string }
	}
}

type summaryReader interface {
	CachedSummary(context.Context, account.Account, string) (mail.Summary, bool, error)
}

func (g *gmailBackend) metadata(ctx context.Context, id string) (gmailMessage, error) {
	var m gmailMessage
	if !validGmailID(id) {
		return m, errGmailResponse
	}
	q := url.Values{"format": {"metadata"}, "fields": {"id,threadId,labelIds,internalDate,sizeEstimate,payload/headers"}}
	err := g.request(ctx, "messages/"+url.PathEscape(id), q, nil, &m)
	if err == nil && m.ID != id {
		return m, errGmailResponse
	}
	return m, err
}

func (m gmailMessage) summary(uid mail.LocalID) mail.Summary {
	timestamp, _ := strconv.ParseInt(m.InternalDate, 10, 64)
	s := mail.Summary{UID: uid, Validity: gmailGeneration,
		RemoteID: m.ID, RemoteThread: m.ThreadID, Labels: strings.Join(m.LabelIDs, " "),
		ReceivedAt: timestamp, Date: time.UnixMilli(timestamp),
		Seen: !slices.Contains(m.LabelIDs, "UNREAD"), Size: m.SizeEstimate,
	}
	var raw strings.Builder
	for _, h := range m.Payload.Headers {
		if h.Name == "" || strings.ContainsAny(h.Name, " \t:\r\n") {
			continue
		}
		// Unfold before parsing so a value can't inject another header.
		raw.WriteString(h.Name + ": " + headerSpaces.Replace(h.Value) + "\r\n")
	}
	raw.WriteString("\r\n")
	s.ApplyHeaders(codec.ParseHeaders([]byte(raw.String())))
	return s
}

// Gmail lists only IDs. Bound concurrent metadata reads, retain list order
// and commit nothing if even one request fails transiently.
func (g *gmailBackend) resolve(ctx context.Context, folder string, ids []string, reuse bool) (items []mail.Summary, removed []mail.LocalID, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	messages := make([]gmailMessage, len(ids))
	cached := make([]mail.Summary, len(ids))
	if reader, ok := g.client.IDs.(summaryReader); ok && reuse {
		for i, id := range ids {
			s, found, e := reader.CachedSummary(ctx, g.account, id)
			if e != nil {
				return nil, nil, e
			}
			if found && slices.Contains(s.GmailFolders(), folder) {
				cached[i] = s
			}
		}
	}
	var wg sync.WaitGroup
	var first sync.Once
	for worker := 0; worker < min(4, len(ids)); worker++ {
		wg.Go(func() {
			for i := worker; i < len(ids) && ctx.Err() == nil; i += 4 {
				if cached[i].UID != 0 {
					continue
				}
				msg, e := g.metadata(ctx, ids[i])
				if errors.Is(e, errGmailMissing) {
					continue
				}
				if e != nil {
					first.Do(func() { err = e; cancel() })
					return
				}
				messages[i] = msg
			}
		})
	}
	wg.Wait()
	if err != nil {
		return nil, nil, err
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	for i, m := range messages {
		if cached[i].UID != 0 {
			items = append(items, cached[i])
			continue
		}
		key, e := g.client.IDs.LocalID(ctx, g.account, ids[i])
		if e != nil {
			return nil, nil, e
		}
		if m.ID == "" {
			removed = append(removed, mail.LocalID(key))
			continue
		}
		s := m.summary(mail.LocalID(key))
		if folder == "" || slices.Contains(s.GmailFolders(), folder) {
			items = append(items, s)
		}
	}
	return items, removed, nil
}

func (g *gmailBackend) Page(ctx context.Context, folder string, p protocol.PageRequest) (protocol.FolderPage, error) {
	return g.list(ctx, folder, p, "")
}
func (g *gmailBackend) Search(ctx context.Context, folder, query string) (protocol.FolderPage, error) {
	if strings.TrimSpace(query) == "" || len(query) > 4096 || g.client.IDs == nil {
		return protocol.FolderPage{}, protocol.ErrInvalidTarget
	}
	return g.list(ctx, folder, protocol.PageRequest{Limit: 100}, query)
}
func (g *gmailBackend) list(ctx context.Context, folder string, p protocol.PageRequest, query string) (protocol.FolderPage, error) {
	var page protocol.FolderPage
	if folder == "" || p.Offset != 0 && p.Token == "" {
		return page, protocol.ErrInvalidTarget
	}
	if p.Limit == 0 || p.Limit > 200 {
		p.Limit = 100
	}
	page.Cursor = p.Cursor
	if p.Token == "" && query == "" && p.Cursor == "" {
		// Read the baseline before listing: concurrent arrivals will replay in history.
		var profile gmailProfile
		if err := g.request(ctx, "profile", nil, nil, &profile); err != nil {
			return page, err
		}
		if profile.HistoryID == "" || !strings.EqualFold(profile.EmailAddress, g.account.Email) {
			return page, errGmailResponse
		}
		page.Cursor = profile.HistoryID
	}
	q := url.Values{"maxResults": {strconv.Itoa(int(p.Limit))}}
	if query != "" {
		q.Set("q", query)
	}
	if folder != mail.GmailAll {
		q.Set("labelIds", folder)
	}
	if folder == "TRASH" || folder == "SPAM" {
		q.Set("includeSpamTrash", "true")
	}
	if p.Token != "" {
		q.Set("pageToken", p.Token)
	}
	var data struct {
		NextPageToken string
		Messages      []struct{ ID string }
	}
	if err := g.request(ctx, "messages", q, nil, &data); err != nil {
		return page, err
	}
	ids := make([]string, len(data.Messages))
	for i, m := range data.Messages {
		ids[i] = m.ID
	}
	items, _, err := g.resolve(ctx, folder, ids, p.Cursor != "")
	if err != nil {
		return protocol.FolderPage{}, err
	}
	page.Items = items
	page.Validity = gmailGeneration
	page.NextPage = data.NextPageToken
	page.More = page.NextPage != ""
	return page, nil
}

type gmailEvent struct{ Message struct{ ID string } }
type gmailHistory struct {
	HistoryID, NextPageToken string
	History                  []struct {
		Messages                                                   []struct{ ID string }
		MessagesAdded, MessagesDeleted, LabelsAdded, LabelsRemoved []gmailEvent
	}
}

// History is mailbox-wide. Recheck the final label set of each changed
// message, including removals; filtering the history itself loses moves.
func (g *gmailBackend) Sync(ctx context.Context, folder string, state protocol.SyncState, limit uint32) (protocol.SyncChanges, error) {
	full := protocol.SyncChanges{Full: true}
	if state.Cursor == "" || state.Validity != gmailGeneration {
		return full, nil
	}
	if limit == 0 || limit > 200 {
		limit = 100
	}
	q := url.Values{"startHistoryId": {state.Cursor}}
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for {
		var data gmailHistory
		err := g.request(ctx, "history", q, nil, &data)
		if errors.Is(err, errGmailMissing) {
			return full, nil
		}
		if err != nil {
			return protocol.SyncChanges{}, err
		}
		for _, h := range data.History {
			for _, m := range h.Messages {
				add(m.ID)
			}
			for _, group := range [][]gmailEvent{h.MessagesAdded, h.MessagesDeleted, h.LabelsAdded, h.LabelsRemoved} {
				for _, event := range group {
					add(event.Message.ID)
				}
			}
		}
		if len(ids) > int(limit) {
			return full, nil
		}
		if data.NextPageToken != "" {
			if data.NextPageToken == q.Get("pageToken") {
				return protocol.SyncChanges{}, errGmailResponse
			}
			q.Set("pageToken", data.NextPageToken)
			continue
		}
		if data.HistoryID == "" {
			return protocol.SyncChanges{}, errGmailResponse
		}
		items, removed, err := g.resolve(ctx, "", ids, false)
		if err != nil {
			return protocol.SyncChanges{}, err
		}
		return protocol.SyncChanges{Validity: gmailGeneration, Added: items, Removed: removed, Cursor: data.HistoryID, NextPage: state.NextPage, More: state.NextPage != ""}, nil
	}
}
