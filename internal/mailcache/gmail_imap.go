package mailcache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func usesLabels(ctx context.Context, q rowReader, a account.Account) (bool, error) {
	if a.Protocol() == account.Gmail {
		return true, nil
	}
	var active bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM gmail_imap_pages WHERE scope=?)", Scope(a)).Scan(&active)
	return active, err
}

// GmailIMAPState returns the previously indexed physical UIDs, including
// older messages reached via a sparse label rather than an All Mail page.
func (c *Cache) GmailIMAPState(ctx context.Context, a account.Account, source, folder string, more bool) (int, []mail.Summary, error) {
	key := Scope(a)
	var depth int
	err := c.db.QueryRowContext(ctx, "SELECT depth FROM gmail_imap_pages WHERE scope=? AND folder=? AND source=?", key, folder, source).Scan(&depth)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	if more || depth == 0 {
		depth += 100
	}
	rows, err := c.db.QueryContext(ctx, `SELECT summary FROM messages WHERE scope=? AND folder='' AND json_extract(summary,'$.IMAP.Folder')=?`, key, source)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var known []mail.Summary
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return 0, nil, err
		}
		var s mail.Summary
		if err = json.Unmarshal(data, &s); err != nil {
			return 0, nil, err
		}
		known = append(known, s)
	}
	return depth, known, rows.Err()
}

func (c *Cache) StoreGmailIMAP(ctx context.Context, a account.Account, folder string, page protocol.GmailIMAPPage, known []mail.Summary) error {
	if a.Protocol() != account.IMAP || page.Source == "" || page.Validity == 0 {
		return protocol.ErrInvalidTarget
	}
	key := Scope(a)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A reconnect without the extension must start with a fresh ordinary
	// folder snapshot, never synthetic UIDs.
	if _, err = tx.ExecContext(ctx, "DELETE FROM mailboxes WHERE scope=?", key); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder<>''", key); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM gmail_imap_pages WHERE scope=? AND source=? AND validity<>?", key, page.Source, page.Validity); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO gmail_imap_pages VALUES(?,?,?,?,?,?)", key, folder, page.Source, page.Validity, page.Depth, page.More); err != nil {
		return err
	}
	previous := map[string]mail.Summary{}
	for _, s := range known {
		previous[s.RemoteID] = s
	}
	for _, s := range page.Items {
		if s.IMAP == nil || s.IMAP.Folder != page.Source || s.IMAP.Validity != page.Validity || s.IMAP.UID == 0 || s.RemoteID == "" {
			return protocol.ErrInvalidTarget
		}
		old, exists := previous[s.RemoteID]
		delete(previous, s.RemoteID)
		if exists && old.IMAP.Validity == page.Validity && old.IMAP.UID == s.IMAP.UID && old.Seen == s.Seen && old.RemoteThread == s.RemoteThread && slices.Equal(old.IMAP.Views, s.IMAP.Views) {
			continue
		}
		var id uint32
		err = tx.QueryRowContext(ctx, `INSERT INTO remote_ids(scope,remote) VALUES(?,?) ON CONFLICT(scope,remote) DO UPDATE SET remote=excluded.remote RETURNING local`, key, s.RemoteID).Scan(&id)
		if err != nil {
			return err
		}
		s.UID = mail.LocalID(id)
		s.Validity = page.Validity
		if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder='' AND uid=? AND validity<>?", key, id, page.Validity); err != nil {
			return err
		}
		if err = putGmailSummary(ctx, tx, key, s); err != nil {
			return err
		}
	}
	for _, s := range previous {
		if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder='' AND uid=?", key, s.UID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func projectIMAPMove(ctx context.Context, tx *sql.Tx, op Operation, s *mail.Summary) error {
	var data []byte
	if err := tx.QueryRowContext(ctx, "SELECT data FROM folders WHERE scope=?", op.Scope).Scan(&data); err != nil {
		return err
	}
	var folders []mail.Folder
	if err := json.Unmarshal(data, &folders); err != nil {
		return err
	}
	s.ApplyIMAPMove(folders, op.Folder, op.Target)
	return nil
}
