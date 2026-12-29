package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

func (c *Cache) graphState(ctx context.Context, key, folder string) (protocol.SyncState, bool, error) {
	var state protocol.SyncState
	err := c.db.QueryRowContext(ctx, "SELECT cursor,next_page FROM graph_sync WHERE scope=? AND folder=?", key, folder).Scan(&state.Cursor, &state.NextPage)
	if errors.Is(err, sql.ErrNoRows) {
		return state, false, nil
	}
	return state, err == nil, err
}

// A removal belongs to its source folder. The destination may already have
// reported the same immutable ID or an offline move may have projected it.
func removeGraphRow(ctx context.Context, tx *sql.Tx, key, folder string, uid mail.LocalID) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND folder='' AND uid=?
 AND json_extract(summary,'$.GraphFolder')=?`, key, uid, folder)
	return err
}

func applyGraphDelta(ctx context.Context, tx *sql.Tx, key, folder string, d protocol.SyncChanges) error {
	if folder == "" || (d.Cursor == "") == (d.NextPage == "") {
		return errors.New("无效的 Graph 同步进度")
	}
	if d.ResetFolder {
		// Keep the previous offline view until a replacement baseline completes.
		// Cascading the prior cursor also discards any abandoned rebuild.
		if _, err := tx.ExecContext(ctx, "DELETE FROM graph_sync WHERE scope=? AND folder=?", key, folder); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO graph_sync(scope,folder,cursor,next_page) VALUES(?,?,?,?)
 ON CONFLICT(scope,folder) DO UPDATE SET cursor=excluded.cursor,next_page=excluded.next_page`, key, folder, d.Cursor, d.NextPage); err != nil {
		return err
	}
	if d.ResetFolder {
		if _, err := tx.ExecContext(ctx, `INSERT INTO graph_pending SELECT scope,label,uid FROM gmail_labels WHERE scope=? AND label=?`, key, folder); err != nil {
			return err
		}
	}
	for _, uid := range d.Removed {
		if err := removeGraphRow(ctx, tx, key, folder, uid); err != nil {
			return err
		}
	}
	for _, s := range d.Added {
		if s.Validity != d.Validity || s.GraphFolder == "" {
			return protocol.ErrInvalidTarget
		}
		if err := putSharedSummary(ctx, tx, key, s); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM graph_pending WHERE scope=? AND folder=? AND uid=?", key, s.GraphFolder, s.UID); err != nil {
			return err
		}
	}
	if d.Cursor != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND folder='' AND json_extract(summary,'$.GraphFolder')=?
 AND uid IN (SELECT uid FROM graph_pending WHERE scope=? AND folder=?)`, key, folder, key, folder); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM graph_pending WHERE scope=? AND folder=?", key, folder)
		return err
	}
	return nil
}
