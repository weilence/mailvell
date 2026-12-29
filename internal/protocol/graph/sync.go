package graph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
)

var errResponse = errors.New("Microsoft Graph 返回了无效的邮件或文件夹数据")

// Never infer a folder's purpose from a localized or user-chosen display name.
func (b *backend) roles(ctx context.Context) (map[string]mail.FolderRole, error) {
	known := map[string]mail.FolderRole{"inbox": mail.RoleInbox, "sentitems": mail.RoleSent, "drafts": mail.RoleDrafts, "deleteditems": mail.RoleTrash, "junkemail": mail.RoleJunk, "archive": mail.RoleArchive}
	var requests []map[string]string
	for k := range known {
		requests = append(requests, map[string]string{"id": k, "method": "GET", "url": "/me/mailFolders/" + k + "?$select=id"})
	}
	var batch struct {
		Responses []struct {
			ID     string
			Status int
			Body   struct{ ID string }
		}
	}
	if err := b.call(ctx, "POST", "$batch", map[string]any{"requests": requests}, &batch); err != nil {
		return nil, err
	}
	roles := map[string]mail.FolderRole{}
	for _, r := range batch.Responses {
		if r.Status == 404 && r.ID != "inbox" {
			continue
		}
		if r.Status != 200 || !validID(r.Body.ID) || known[r.ID] == "" {
			return nil, errResponse
		}
		roles[r.Body.ID] = known[r.ID]
		delete(known, r.ID)
	}
	if known["inbox"] != "" {
		return nil, errResponse
	}
	return roles, nil
}

func (b *backend) Folders(ctx context.Context) ([]mail.Folder, error) {
	roles, err := b.roles(ctx)
	if err != nil {
		return nil, err
	}
	type dir struct{ path, parent string }
	queue := []dir{{"me/mailFolders", ""}}
	var folders []mail.Folder
	seen := map[string]bool{}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		path := d.path + "?$top=100&$select=id,displayName,childFolderCount,unreadItemCount"
		for path != "" {
			var page struct {
				Value []struct {
					ID, DisplayName                   string
					ChildFolderCount, UnreadItemCount uint32
				}
				Next string `json:"@odata.nextLink"`
			}
			if err = b.call(ctx, "GET", path, nil, &page); err != nil {
				return nil, err
			}
			if page.Value == nil {
				return nil, errResponse
			}
			for _, v := range page.Value {
				if !validID(v.ID) || seen[v.ID] {
					return nil, errResponse
				}
				seen[v.ID] = true
				f := mail.Folder{Name: v.ID, Display: v.DisplayName, Role: roles[v.ID], ParentID: d.parent, Selectable: true, CountKnown: true, Unseen: v.UnreadItemCount}
				if f.Role == mail.RoleInbox {
					f.Name = "INBOX"
				}
				folders = append(folders, f)
				if v.ChildFolderCount > 0 {
					queue = append(queue, dir{"me/mailFolders/" + v.ID + "/childFolders", f.Name})
				}
			}
			if page.Next != "" && (!strings.HasPrefix(page.Next, root) || page.Next == path || len(page.Value) == 0) {
				return nil, errResponse
			}
			path = page.Next
		}
	}
	for _, f := range folders {
		if f.Role == mail.RoleInbox {
			return folders, nil
		}
	}
	return nil, errResponse
}

type message struct {
	Removed                                        *struct{ Reason string } `json:"@removed"`
	ParentFolderID                                 string
	ID, ConversationID, InternetMessageID, Subject string
	ReceivedDateTime                               time.Time
	IsRead, HasAttachments                         bool
	InternetMessageHeaders                         []struct{ Name, Value string }
}

var unfold = strings.NewReplacer("\r", " ", "\n", " ")

func (m message) summary(uid uint32) mail.Summary {
	s := mail.Summary{
		UID: mail.LocalID(uid), Validity: generation, RemoteID: m.ID, RemoteThread: m.ConversationID,
		Subject: m.Subject, MessageID: strings.Trim(m.InternetMessageID, "<>"),
		Date: m.ReceivedDateTime, ReceivedAt: m.ReceivedDateTime.UnixMilli(),
		Seen: m.IsRead, HasAttachments: m.HasAttachments,
	}
	var headers strings.Builder
	for _, h := range m.InternetMessageHeaders {
		if h.Name == "" || strings.ContainsAny(h.Name, " \t:\r\n") {
			continue
		}
		headers.WriteString(h.Name + ": " + unfold.Replace(h.Value) + "\r\n")
	}
	headers.WriteString("\r\n")
	s.ApplyHeaders(codec.ParseHeaders([]byte(headers.String())))
	return s
}

func (b *backend) Page(ctx context.Context, folder string, r protocol.PageRequest) (protocol.FolderPage, error) {
	page := protocol.FolderPage{Validity: generation}
	if !validID(folder) || b.client.IDs == nil {
		return page, protocol.ErrInvalidTarget
	}
	limit := r.Limit
	if limit == 0 {
		limit = 100
	}
	path := fmt.Sprintf("me/mailFolders/%s/messages?$select="+fields+"&$orderby=receivedDateTime%%20desc&$top=%d", folder, min(limit, 100))
	seen := map[string]bool{}
	for path != "" {
		var data struct {
			Value []message
			Next  string `json:"@odata.nextLink"`
		}
		if err := b.call(ctx, "GET", path, nil, &data); err != nil {
			return page, err
		}
		if data.Value == nil || data.Next != "" && (!strings.HasPrefix(data.Next, root) || data.Next == path || len(data.Value) == 0) {
			return page, errResponse
		}
		for i, m := range data.Value {
			if !validID(m.ID) || seen[m.ID] {
				return page, errResponse
			}
			seen[m.ID] = true
			if r.Offset > 0 {
				r.Offset--
				continue
			}
			uid, err := b.client.IDs.LocalID(ctx, b.account, m.ID)
			if err != nil {
				return page, err
			}
			item := m.summary(uid)
			item.GraphFolder = folder
			page.Items = append(page.Items, item)
			if len(page.Items) == int(limit) {
				page.More = data.Next != "" || i+1 < len(data.Value)
				return page, nil
			}
		}
		path = data.Next
	}
	return page, nil
}
