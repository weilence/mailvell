package mailcore

import (
	"context"
	"net/url"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/weilence/mailvell/internal/mail"
)

// UnreadSession supplies exact message counts for a small batch of folders
// whose directory listing omitted counts. Missing entries remain unknown.
type UnreadSession interface {
	UnreadCounts(context.Context, []string) map[string]uint32
}

func (s *Session) UnreadCounts(ctx context.Context, folders []string) map[string]uint32 {
	counts := make(map[string]uint32)
	// Pipeline STATUS so a batch needs only one round-trip on most servers.
	_ = s.run(ctx, func() error {
		cmds := make([]*imapclient.StatusCommand, len(folders))
		for i, f := range folders {
			cmds[i] = s.client.Status(f, &imap.StatusOptions{NumUnseen: true})
		}
		for i, cmd := range cmds {
			data, err := cmd.Wait()
			if err == nil && data.NumUnseen != nil {
				counts[folders[i]] = *data.NumUnseen
			}
		}
		return nil
	})
	return counts
}

func (g *gmailBackend) UnreadCounts(ctx context.Context, folders []string) map[string]uint32 {
	counts := make(map[string]uint32)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, f := range folders {
		wg.Go(func() {
			n, err := g.unreadCount(ctx, f)
			if err == nil {
				mu.Lock()
				counts[f] = n
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return counts
}

func (g *gmailBackend) unreadCount(ctx context.Context, folder string) (uint32, error) {
	if !validGmailID(folder) {
		return 0, ErrInvalidTarget
	}
	if folder != mail.GmailAll {
		var data struct{ MessagesUnread *uint32 }
		err := g.request(ctx, "labels/"+url.PathEscape(folder), url.Values{"fields": {"messagesUnread"}}, nil, &data)
		if err != nil {
			return 0, err
		}
		if data.MessagesUnread == nil {
			return 0, errGmailResponse
		}
		return *data.MessagesUnread, nil
	}
	// All Mail is synthetic. UNREAD can also include Spam and Trash, and
	// messages.list's resultSizeEstimate isn't an exact count. Only ask for
	// IDs, with the default exclusion of Spam and Trash.
	q := url.Values{"labelIds": {"UNREAD"}, "maxResults": {"500"}, "fields": {"nextPageToken,messages/id"}}
	var total uint32
	for {
		var page struct {
			Messages      []struct{ ID string }
			NextPageToken string
		}
		if err := g.request(ctx, "messages", q, nil, &page); err != nil {
			return 0, err
		}
		total += uint32(len(page.Messages))
		if page.NextPageToken == "" {
			return total, nil
		}
		if page.NextPageToken == q.Get("pageToken") {
			return 0, errGmailResponse
		}
		q.Set("pageToken", page.NextPageToken)
	}
}
