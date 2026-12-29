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

// State returns the cached UIDs and synchronization baseline of a folder.
// ok is false when the folder has no cached state or its rows disagree about
// UIDVALIDITY; the caller then reloads the newest page. An empty mailbox with
// a recorded UIDVALIDITY is valid state and can be synced incrementally.
func (c *Cache) State(ctx context.Context, a account.Account, folder string) (protocol.SyncState, bool, error) {
	var state protocol.SyncState
	key := Scope(a)
	if a.Protocol() == account.Gmail {
		return c.gmailState(ctx, key, folder)
	}
	if a.Protocol() == account.Graph {
		return c.graphState(ctx, key, folder)
	}
	var one int
	err := c.db.QueryRowContext(ctx, "SELECT 1 FROM mailboxes WHERE scope=? AND folder=?", key, folder).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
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
			return protocol.SyncState{}, false, nil
		}
		state.UIDs = append(state.UIDs, mail.LocalID(uid))
		if !headersFetched {
			state.HeaderUIDs = append(state.HeaderUIDs, mail.LocalID(uid))
		}
	}
	if err = rows.Err(); err != nil {
		return state, false, err
	}
	if len(state.UIDs) == 0 {
		if !rowFound || rowValidity == 0 {
			return protocol.SyncState{}, false, nil
		}
		state.Validity = rowValidity
	} else if rowFound && rowValidity != 0 && rowValidity != state.Validity {
		return protocol.SyncState{}, false, nil
	}
	if rowFound {
		state.UIDNext = mail.LocalID(uidNext)
		state.HighestModSeq = modSeq
	}
	return state, true, nil
}

// ApplySync merges an incremental refresh into the cache. Flag changes keep
// the stored hash, preview and attachment marker of each message.
func (c *Cache) ApplySync(ctx context.Context, a account.Account, folder string, changes protocol.SyncChanges) error {
	if changes.Full || changes.Validity == 0 {
		return errors.New("incremental sync result required")
	}
	key := Scope(a)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if a.Protocol() == account.Gmail {
		if err = applyGmailHistory(ctx, tx, key, changes); err != nil {
			return err
		}
		return tx.Commit()
	}
	if a.Protocol() == account.Graph {
		if err = applyGraphDelta(ctx, tx, key, folder, changes); err != nil {
			return err
		}
		return tx.Commit()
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
		var s mail.Summary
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
		var s mail.Summary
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
func (c *Cache) StorePage(ctx context.Context, a account.Account, folder string, p Page, first bool) error {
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
	if a.Protocol() == account.Gmail {
		if err = storeGmailPage(ctx, tx, key, folder, p, first); err != nil {
			return err
		}
		return tx.Commit()
	}
	if a.Protocol() == account.Graph {
		for _, s := range p.Items {
			s.GraphFolder = folder
			if err = putSharedSummary(ctx, tx, key, s); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if first {
		if _, err = tx.ExecContext(ctx, "DELETE FROM gmail_imap_pages WHERE scope=?", key); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder=''", key); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO mailboxes VALUES(?,?,?)", key, folder, p.More); err != nil {
		return err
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
	if _, err = tx.ExecContext(ctx, `DELETE FROM messages WHERE scope=? AND folder=? AND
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
