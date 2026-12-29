package graph

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

const fields = "id,parentFolderId,receivedDateTime,subject,internetMessageId,conversationId,isRead,hasAttachments,internetMessageHeaders"

type deltaPage struct {
	Value []message
	Next  string `json:"@odata.nextLink"`
	Delta string `json:"@odata.deltaLink"`
}

func validDeltaLink(link string) bool {
	u, err := url.Parse(link)
	return err == nil && strings.HasPrefix(link, root) && strings.HasSuffix(u.Path, "/messages/delta") && u.RawQuery != ""
}

// Commit one page at a time. A nextLink resumes an unfinished round, while
// a deltaLink starts the next round. Both are opaque and specific to a folder.
func (b *backend) Sync(ctx context.Context, folder string, state protocol.SyncState, limit uint32) (protocol.SyncChanges, error) {
	var d protocol.SyncChanges
	if !validID(folder) || b.client.IDs == nil {
		return d, protocol.ErrInvalidTarget
	}
	if limit == 0 {
		limit = 100
	}
	start := fmt.Sprintf("me/mailFolders/%s/messages/delta?$select=%s&$orderby=receivedDateTime%%20desc&$top=%d", folder, fields, min(limit, 100))
	path := state.NextPage
	if path == "" {
		path = state.Cursor
	}
	if path == "" || !validDeltaLink(path) {
		path = start
	}
	var p deltaPage
	err := b.call(ctx, "GET", path, nil, &p)
	if errors.Is(err, errDeltaExpired) && path != start {
		path = start
		err = b.call(ctx, "GET", path, nil, &p)
	}
	if err != nil {
		return d, err
	}
	if p.Value == nil || (p.Next == "") == (p.Delta == "") || p.Next != "" && (!validDeltaLink(p.Next) || p.Next == path) || p.Delta != "" && !validDeltaLink(p.Delta) {
		return d, errResponse
	}
	d = protocol.SyncChanges{Validity: generation, Cursor: p.Delta, NextPage: p.Next, More: p.Next != "", ResetFolder: path == start}
	// Delta may report multiple changes to the same message in one response.
	last := map[string]int{}
	for i, m := range p.Value {
		last[m.ID] = i
	}
	for i, m := range p.Value {
		if !validID(m.ID) {
			return protocol.SyncChanges{}, errResponse
		}
		if last[m.ID] != i {
			continue
		}
		if m.Removed != nil {
			if err = b.reconcileRemoval(ctx, folder, m.ID, &d); err != nil {
				return protocol.SyncChanges{}, err
			}
			continue
		}
		if m.ReceivedDateTime.IsZero() {
			id := m.ID
			if err = b.call(ctx, "GET", "me/messages/"+id+"?$select="+fields, nil, &m); err != nil {
				return protocol.SyncChanges{}, err
			}
			if m.ID != id || m.ReceivedDateTime.IsZero() {
				return protocol.SyncChanges{}, errResponse
			}
		}
		uid, err := b.client.IDs.LocalID(ctx, b.account, m.ID)
		if err != nil {
			return protocol.SyncChanges{}, err
		}
		s := m.summary(uid)
		s.GraphFolder = folder
		d.Added = append(d.Added, s)
	}
	return d, nil
}

type cachedSummaries interface {
	CachedSummary(context.Context, account.Account, string) (mail.Summary, bool, error)
}

// A source-folder tombstone can mean either a move or a deletion. Resolve
// only IDs still indexed in this folder, never a destination already updated.
func (b *backend) reconcileRemoval(ctx context.Context, folder, id string, d *protocol.SyncChanges) error {
	cache, ok := b.client.IDs.(cachedSummaries)
	if !ok {
		return nil
	}
	s, found, err := cache.CachedSummary(ctx, b.account, id)
	if err != nil || !found || s.GraphFolder != folder {
		return err
	}
	var current struct{ ID, ParentFolderID string }
	err = b.call(ctx, "GET", "me/messages/"+id+"?$select=id,parentFolderId", nil, &current)
	if errors.Is(err, protocol.ErrInvalidTarget) && protocol.IsPermanent(err) {
		d.Removed = append(d.Removed, s.UID)
		return nil
	}
	if err != nil {
		return err
	}
	if current.ID != id || !validID(current.ParentFolderID) {
		return errResponse
	}
	s.GraphFolder = current.ParentFolderID
	if folder != "INBOX" {
		var inbox struct{ ID string }
		if err = b.call(ctx, "GET", "me/mailFolders/inbox?$select=id", nil, &inbox); err != nil {
			return err
		}
		if current.ParentFolderID == inbox.ID {
			s.GraphFolder = "INBOX"
		}
	}
	d.Added = append(d.Added, s)
	return nil
}
