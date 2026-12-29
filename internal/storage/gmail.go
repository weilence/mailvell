package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

// Native API IDs identify a message across the account. The empty folder is
// reserved for its single stored row. Ordinary IMAP keys include the mailbox.
func messageFolder(a account.Account, folder string, s mail.Summary) string {
	if a.Protocol() != account.IMAP || s.IMAP != nil {
		return ""
	}
	return folder
}

func folderFilter(shared bool) string {
	if shared {
		return `folder='' AND (scope,uid) IN (SELECT scope,uid FROM gmail_labels WHERE scope=? AND label=?)`
	}
	return "scope=? AND folder=?"
}

func (c *Cache) gmailState(ctx context.Context, key, folder string) (protocol.SyncState, bool, error) {
	var s protocol.SyncState
	err := c.db.QueryRowContext(ctx, `SELECT cursor,validity,p.folder IS NULL,COALESCE(next_page,'')
 FROM gmail_history h LEFT JOIN gmail_pages p ON p.scope=h.scope AND p.folder=? WHERE h.scope=?`, folder, key).Scan(&s.Cursor, &s.Validity, &s.NeedsPage, &s.NextPage)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

// A body may have arrived through another label since prefetch was queued.
func (c *Cache) HasBody(ctx context.Context, a account.Account, folder string, s mail.Summary) bool {
	_, _, err := c.bodyRef(ctx, a, folder, s)
	return err == nil
}

// CachedSummary is used only for listing an already reconciled mailbox.
// History and remote searches always resolve current metadata from Google.
func (c *Cache) CachedSummary(ctx context.Context, a account.Account, id string) (mail.Summary, bool, error) {
	var data []byte
	var s mail.Summary
	err := c.db.QueryRowContext(ctx, `SELECT summary FROM remote_ids r JOIN messages m ON m.scope=r.scope AND m.uid=r.local AND m.folder=''
 WHERE r.scope=? AND r.remote=?`, Scope(a), id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	err = json.Unmarshal(data, &s)
	return s, err == nil && s.RemoteID == id, err
}

func storeGmailPage(ctx context.Context, tx *sql.Tx, key, folder string, p Page, first bool) error {
	if first {
		if p.Cursor == "" || p.Validity == 0 {
			return errors.New("missing mailbox baseline")
		}
		// A lost history baseline invalidates all label tokens together. Keep
		// matching objects and their grants when rebuilding the first page.
		if p.Reset {
			if _, err := tx.ExecContext(ctx, "DELETE FROM gmail_history WHERE scope=?", key); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO gmail_history(scope,cursor,validity) VALUES(?,?,?)", key, p.Cursor, p.Validity); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO gmail_pages(scope,folder,next_page) VALUES(?,?,?)", key, folder, p.NextPage); err != nil {
		return err
	}
	for _, s := range p.Items {
		if p.Validity != 0 && s.Validity != p.Validity {
			return protocol.ErrInvalidTarget
		}
		if err := putSharedSummary(ctx, tx, key, s); err != nil {
			return err
		}
	}
	if p.Reset {
		ids := make([]mail.LocalID, 0, len(p.Items))
		for _, s := range p.Items {
			ids = append(ids, s.UID)
		}
		data, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND (folder<>'' OR validity<>? OR uid NOT IN (SELECT value FROM json_each(?)))`, key, p.Validity, string(data))
		return err
	}
	return nil
}

func applyGmailHistory(ctx context.Context, tx *sql.Tx, key string, d protocol.SyncChanges) error {
	if d.Cursor == "" {
		return errors.New("missing history cursor")
	}
	for _, uid := range d.Removed {
		if _, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder='' AND validity=? AND uid=?", key, d.Validity, uid); err != nil {
			return err
		}
	}
	for _, s := range d.Added {
		if s.Validity != d.Validity {
			return protocol.ErrInvalidTarget
		}
		if err := putSharedSummary(ctx, tx, key, s); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, "UPDATE gmail_history SET cursor=? WHERE scope=? AND validity=?", d.Cursor, key, d.Validity)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}

func putSharedSummary(ctx context.Context, tx *sql.Tx, key string, s mail.Summary) error {
	if s.UID == 0 || s.Validity == 0 || s.RemoteID == "" {
		return protocol.ErrInvalidTarget
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO messages(scope,folder,validity,uid,summary,summary_search,has_attachments) VALUES(?,'',?,?,?,?,?)
 ON CONFLICT(scope,folder,validity,uid) DO UPDATE SET summary=excluded.summary,summary_search=excluded.summary_search,has_attachments=MAX(messages.has_attachments,excluded.has_attachments)`, key, s.Validity, s.UID, data, summarySearch(s), s.HasAttachments); err != nil {
		return err
	}
	return indexViews(ctx, tx, key, s)
}

func indexViews(ctx context.Context, tx *sql.Tx, key string, s mail.Summary) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM gmail_labels WHERE scope=? AND uid=?", key, s.UID); err != nil {
		return err
	}
	labels := s.GmailFolders()
	if s.GraphFolder != "" {
		labels = []string{s.GraphFolder}
	} else if s.IMAP != nil {
		labels = s.IMAP.Views
	}
	for _, label := range labels {
		if _, err := tx.ExecContext(ctx, "INSERT INTO gmail_labels(scope,validity,uid,label) VALUES(?,?,?,?)", key, s.Validity, s.UID, label); err != nil {
			return err
		}
	}
	return nil
}
