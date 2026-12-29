package mailcache

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

// State returns the cached UIDs and synchronization baseline of a folder.
// ok is false when the folder has no cached state or its rows disagree about
// UIDVALIDITY; the caller then reloads the newest page. An empty mailbox with
// a recorded UIDVALIDITY is valid state and can be synced incrementally.
func (c *Cache) State(ctx context.Context, a mc.Account, folder string) (mc.SyncState, bool, error) {
	var state mc.SyncState
	key := Scope(a)
	var one int
	err := c.db.QueryRowContext(ctx, "SELECT 1 FROM mailboxes WHERE scope=? AND folder=?", key, folder).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	if a.Protocol() != mc.IMAP {
		err = c.db.QueryRowContext(ctx, "SELECT cursor,next_page,validity FROM remote_sync JOIN folder_sync USING(scope,folder) WHERE scope=? AND folder=?", key, folder).Scan(&state.Cursor, &state.NextPage, &state.Validity)
		if errors.Is(err, sql.ErrNoRows) {
			return state, false, nil
		}
		return state, err == nil && state.Cursor != "" && state.Validity != 0, err
	}
	var rowValidity, uidNext uint32
	var modSeq uint64
	rowFound := true
	err = c.db.QueryRowContext(ctx, "SELECT validity,uid_next,highest_modseq FROM folder_sync WHERE scope=? AND folder=?", key, folder).Scan(&rowValidity, &uidNext, &modSeq)
	if errors.Is(err, sql.ErrNoRows) {
		rowFound = false
	} else if err != nil {
		return state, false, err
	}
	rows, err := c.db.QueryContext(ctx, "SELECT validity,uid,COALESCE(json_extract(summary,'$.Headers.Complete'),0) FROM messages WHERE scope=? AND folder=? ORDER BY uid", key, folder)
	if err != nil {
		return state, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var validity, uid uint32
		var headersFetched bool
		if err = rows.Scan(&validity, &uid, &headersFetched); err != nil {
			return state, false, err
		}
		if len(state.UIDs) == 0 {
			state.Validity = validity
		} else if state.Validity != validity {
			return mc.SyncState{}, false, nil
		}
		state.UIDs = append(state.UIDs, mc.LocalID(uid))
		if !headersFetched {
			state.HeaderUIDs = append(state.HeaderUIDs, mc.LocalID(uid))
		}
	}
	if err = rows.Err(); err != nil {
		return state, false, err
	}
	if len(state.UIDs) == 0 {
		if !rowFound || rowValidity == 0 {
			return mc.SyncState{}, false, nil
		}
		state.Validity = rowValidity
	} else if rowFound && rowValidity != 0 && rowValidity != state.Validity {
		return mc.SyncState{}, false, nil
	}
	if rowFound {
		state.UIDNext = mc.LocalID(uidNext)
		state.HighestModSeq = modSeq
	}
	return state, true, nil
}

// ApplySync merges an incremental refresh into the cache. Flag changes keep
// the stored hash, preview and attachment marker of each message.
func (c *Cache) ApplySync(ctx context.Context, a mc.Account, folder string, changes mc.SyncChanges) error {
	if changes.Full || changes.Validity == 0 {
		return errors.New("incremental sync result required")
	}
	key := Scope(a)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if a.Protocol() != mc.IMAP {
		if err = saveCursor(ctx, tx, key, folder, changes.Cursor, changes.NextPage, true); err != nil {
			return err
		}
	}
	// A cached pass from another UIDVALIDITY must never be merged into this
	// one. The caller handles the full-page replacement separately.
	var recordedValidity uint32
	err = tx.QueryRowContext(ctx, "SELECT validity FROM folder_sync WHERE scope=? AND folder=?", key, folder).Scan(&recordedValidity)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && recordedValidity != 0 && recordedValidity != changes.Validity {
		return errors.New("stale mailbox UIDVALIDITY")
	}
	for _, uid := range changes.Removed {
		if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=?", key, folder, changes.Validity, uint32(uid)); err != nil {
			return err
		}
	}
	for uid, seen := range changes.Existing {
		var data []byte
		err := tx.QueryRowContext(ctx, "SELECT summary FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=?", key, folder, changes.Validity, uint32(uid)).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var s mc.Summary
		if err = json.Unmarshal(data, &s); err != nil {
			return err
		}
		if s.Seen == seen {
			continue
		}
		s.Seen = seen
		if data, err = json.Marshal(s); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE messages SET summary=?,summary_search=? WHERE scope=? AND folder=? AND validity=? AND uid=?", data, summarySearch(s), key, folder, changes.Validity, uint32(uid)); err != nil {
			return err
		}
	}
	for uid, headers := range changes.Headers {
		if !headers.Headers.Complete {
			continue
		}
		var data []byte
		err := tx.QueryRowContext(ctx, "SELECT summary FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=?", key, folder, changes.Validity, uint32(uid)).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var s mc.Summary
		if err = json.Unmarshal(data, &s); err != nil {
			return err
		}
		s.ApplyHeaders(headers)
		if data, err = json.Marshal(s); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE messages SET summary=?,summary_search=? WHERE scope=? AND folder=? AND validity=? AND uid=?", data, summarySearch(s), key, folder, changes.Validity, uint32(uid)); err != nil {
			return err
		}
	}
	for _, s := range changes.Added {
		if s.Validity != changes.Validity || s.UID == 0 {
			return errors.New("invalid mailbox UID")
		}
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages(scope,folder,validity,uid,summary,summary_search) VALUES(?,?,?,?,?,?)
 ON CONFLICT(scope,folder,validity,uid) DO UPDATE SET summary=excluded.summary,summary_search=excluded.summary_search`, key, folder, s.Validity, uint32(s.UID), data, summarySearch(s)); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO mailboxes(scope,folder,more) VALUES(?,?,?)
 ON CONFLICT(scope,folder) DO UPDATE SET more=excluded.more`, key, folder, changes.More); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO folder_sync(scope,folder,validity,uid_next,highest_modseq) VALUES(?,?,?,?,?)
 ON CONFLICT(scope,folder) DO UPDATE SET validity=excluded.validity,uid_next=excluded.uid_next,highest_modseq=excluded.highest_modseq`,
		key, folder, changes.Validity, uint32(changes.UIDNext), changes.HighestModSeq); err != nil {
		return err
	}
	return tx.Commit()
}

// StorePage reconciles only the fetched UID interval. A short final page
// also retires the remaining tail. Preserve hashes on matching UIDs.
func (c *Cache) StorePage(ctx context.Context, a mc.Account, folder string, p Page, first bool) error {
	key := Scope(a)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if first {
		if p.Folders != nil {
			data, err := json.Marshal(p.Folders)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO folders VALUES(?,?)", key, data); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO mailboxes VALUES(?,?,?)", key, folder, p.More); err != nil {
		return err
	}
	if a.Protocol() != mc.IMAP {
		if err = saveCursor(ctx, tx, key, folder, p.Cursor, p.NextPage, first); err != nil {
			return err
		}
	}
	validity := p.Validity
	for _, s := range p.Items {
		if validity == 0 {
			validity = s.Validity
		}
		if validity == 0 || s.Validity != validity || s.UID == 0 {
			return errors.New("invalid mailbox UID")
		}
	}
	if len(p.Items) == 0 {
		if first {
			if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder=?", key, folder); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO folder_sync(scope,folder,validity,uid_next,highest_modseq) VALUES(?,?,?,?,?)
 ON CONFLICT(scope,folder) DO UPDATE SET validity=excluded.validity,uid_next=excluded.uid_next,highest_modseq=excluded.highest_modseq`,
				key, folder, validity, uint32(p.UIDNext), p.HighestModSeq); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	uids := make([]uint32, 0, len(p.Items))
	for _, s := range p.Items {
		uids = append(uids, uint32(s.UID))
	}
	ids, err := json.Marshal(uids)
	if err != nil {
		return err
	}
	low, high := uids[len(uids)-1], uids[0]
	if first {
		high = ^uint32(0)
	}
	if !p.More {
		low = 0
	}
	if a.Protocol() != mc.IMAP {
		// Provider keys have no temporal order. Replace only on full refresh;
		// continuation pages are additive, never UID interval reconciliation.
		if first {
			_, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND folder=? AND (validity<>? OR uid NOT IN (SELECT value FROM json_each(?)))`, key, folder, validity, string(ids))
			if err != nil {
				return err
			}
		}
	} else if _, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND folder=? AND
 (validity<>? OR (uid BETWEEN ? AND ? AND uid NOT IN (SELECT value FROM json_each(?))))`, key, folder, validity, low, high, string(ids)); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO messages(scope,folder,validity,uid,summary,summary_search) VALUES(?,?,?,?,?,?)
 ON CONFLICT(scope,folder,validity,uid) DO UPDATE SET summary=excluded.summary,summary_search=excluded.summary_search`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, s := range p.Items {
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if _, err = stmt.ExecContext(ctx, key, folder, s.Validity, s.UID, data, summarySearch(s)); err != nil {
			return err
		}
	}
	if first {
		if _, err = tx.ExecContext(ctx, `INSERT INTO folder_sync(scope,folder,validity,uid_next,highest_modseq) VALUES(?,?,?,?,?)
 ON CONFLICT(scope,folder) DO UPDATE SET validity=excluded.validity,uid_next=excluded.uid_next,highest_modseq=excluded.highest_modseq`,
			key, folder, validity, uint32(p.UIDNext), p.HighestModSeq); err != nil {
			return err
		}
	}
	return tx.Commit()
}
