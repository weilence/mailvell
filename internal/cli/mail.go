package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/storage"
)

func newMailCmd(source profileSource) *cobra.Command {
	cmd := group("mail", "查询和阅读本地邮件")
	access := bindAccess(cmd, source)
	cmd.AddCommand(newMailListCmd(access), newMailSearchCmd(access), newMailReadCmd(access))
	return cmd
}

func mailboxes(ctx context.Context, db *storage.Cache, accounts []account.Account, folder string) ([]storage.QueryMailbox, map[string]string, error) {
	var boxes []storage.QueryMailbox
	ids := map[string]string{}
	for _, a := range accounts {
		folders, err := db.Folders(ctx, a)
		if err != nil {
			return nil, nil, err
		}
		b := storage.QueryMailbox{Account: a, ExcludeDrafts: []string{"Drafts", "DRAFT"}}
		for _, f := range folders {
			role := f.DisplayRole()
			if isDraftFolder(f) {
				b.ExcludeDrafts = append(b.ExcludeDrafts, f.Name)
				continue
			}
			if !f.Selectable {
				continue
			}
			if folder != "" && (f.Name == folder || string(role) == folder) {
				if b.Folder != "" && b.Folder != f.Name {
					return nil, nil, errFolder
				}
				b.Folder = f.Name
			}
		}
		if folder != "" && b.Folder == "" {
			if folder == "inbox" && a.Protocol() == account.IMAP {
				b.Folder = "INBOX"
			} else {
				continue
			}
		}
		ids[storage.Scope(a)] = a.ID
		boxes = append(boxes, b)
	}

	if len(boxes) == 0 {
		return nil, nil, errFolder
	}
	return boxes, ids, nil
}

func summaryRecord(h storage.Hit, accountID string) record {
	s := h.Summary
	unread := !s.Seen
	return record{ID: messageID(h), Account: accountID, Subject: s.Subject, From: s.From, Date: s.Date.Format(time.RFC3339), Unread: &unread}
}

func digest(v ...any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// IDs are locators, not access tokens. Query always intersects the locator
// with authorized scopes and compares the provider identity again.
type locator struct {
	Scope    string `json:"s"`
	Folder   string `json:"f,omitempty"`
	Validity uint32 `json:"v"`
	UID      uint32 `json:"u"`
	Identity string `json:"i"`
}

func messageID(h storage.Hit) string {
	raw, _ := json.Marshal(locator{h.Scope, h.Folder, h.Validity, h.UID, digest(h.Summary.RemoteID, h.Summary.MessageID)})
	return "m_" + base64.RawURLEncoding.EncodeToString(raw)
}

func parseID(id string) (storage.Position, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "m_"))
	var loc locator
	if err != nil || json.Unmarshal(b, &loc) != nil || loc.Scope == "" || loc.UID == 0 {
		return storage.Position{}, errMissing
	}
	return storage.Position{Scope: loc.Scope, Folder: loc.Folder, Validity: loc.Validity, UID: loc.UID}, nil
}
