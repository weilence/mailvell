// Package mailcache stores IMAP snapshots and pending sent copies. It never stores credentials.
package mailcache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
	_ "modernc.org/sqlite"
)

type Cache struct {
	db      *sql.DB
	root    string
	files   sync.Mutex
	limitMu sync.RWMutex
	limits  map[string]int64
}

func DefaultDir() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "Mailvell"), nil
}

var errSchema = errors.New("unsupported cache schema")

// OpenCurrent keeps incompatible caches (including unsaved sent copies and
// local drafts) separate from this build's index and message files.
func OpenCurrent(dir string) (*Cache, error) {
	separate := filepath.Join(dir, "cache-v6")
	if _, err := os.Stat(filepath.Join(separate, "mail.db")); err == nil {
		return Open(separate)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	c, err := Open(dir)
	if errors.Is(err, errSchema) {
		return Open(separate)
	}
	return c, err
}

func Open(dir string) (*Cache, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "mail.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// Serialize short metadata operations. No connection is held while
	// waiting for IMAP or compressing a message.
	db.SetMaxOpenConns(1)
	if err = initSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Cache{db: db, root: dir, limits: map[string]int64{}}, nil
}
func (c *Cache) Close() error { return c.db.Close() }

// SetCacheLimits replaces the per-account body budgets keyed by Scope(a).
// Non-positive limits fall back to mc.DefaultCacheLimit. Changing limits does
// not evict by itself; call Trim to enforce the new budgets.
func (c *Cache) SetCacheLimits(limits map[string]int64) {
	next := make(map[string]int64, len(limits))
	for scope, limit := range limits {
		if limit > 0 && limit != mc.DefaultCacheLimit {
			next[scope] = limit
		}
	}
	c.limitMu.Lock()
	c.limits = next
	c.limitMu.Unlock()
}

// SetCacheLimit sets one account's body budget in bytes. A non-positive limit
// restores mc.DefaultCacheLimit. Call Trim to enforce it.
func (c *Cache) SetCacheLimit(a mc.Account, limit int64) {
	c.limitMu.Lock()
	defer c.limitMu.Unlock()
	if c.limits == nil {
		c.limits = map[string]int64{}
	}
	scope := Scope(a)
	if limit > 0 && limit != mc.DefaultCacheLimit {
		c.limits[scope] = limit
	} else {
		delete(c.limits, scope)
	}
}

func (c *Cache) limitsSnapshot() map[string]int64 {
	c.limitMu.RLock()
	out := make(map[string]int64, len(c.limits))
	for scope, limit := range c.limits {
		out[scope] = limit
	}
	c.limitMu.RUnlock()
	return out
}

func initSchema(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v != 0 && v != 6 {
		return fmt.Errorf("%w %d", errSchema, v)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v == 6 {
		return tx.Commit()
	}
	if v != 0 {
		return fmt.Errorf("%w %d", errSchema, v)
	}
	_, err = tx.Exec(`
 CREATE TABLE folders (
 scope TEXT PRIMARY KEY, data BLOB NOT NULL
 );
 CREATE TABLE mailboxes (
 scope TEXT NOT NULL, folder TEXT NOT NULL, more INTEGER NOT NULL,
 PRIMARY KEY(scope,folder)
 ) WITHOUT ROWID;
 CREATE TABLE folder_sync (
 scope TEXT NOT NULL, folder TEXT NOT NULL,
 validity INTEGER NOT NULL DEFAULT 0,
 uid_next INTEGER NOT NULL DEFAULT 0,
 highest_modseq INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(scope,folder)
 ) WITHOUT ROWID;
 CREATE TABLE objects (
 hash TEXT PRIMARY KEY, size INTEGER NOT NULL, touched INTEGER NOT NULL
 );
 CREATE TABLE messages (
 scope TEXT NOT NULL, folder TEXT NOT NULL, validity INTEGER NOT NULL, uid INTEGER NOT NULL,
 summary BLOB NOT NULL, summary_search TEXT NOT NULL DEFAULT '',
 body_search TEXT NOT NULL DEFAULT '', hash TEXT REFERENCES objects(hash) ON DELETE SET NULL,
 preview TEXT NOT NULL DEFAULT '', has_attachments INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(scope,folder,validity,uid)
 ) WITHOUT ROWID;
 CREATE INDEX by_uid ON messages(scope,folder,uid DESC);
 CREATE INDEX by_hash ON messages(hash);
 CREATE TABLE pending_sent (
 id TEXT PRIMARY KEY, scope TEXT NOT NULL, identity_id TEXT NOT NULL,
 created INTEGER NOT NULL, raw BLOB NOT NULL
 );
 CREATE TABLE operations (
 seq INTEGER PRIMARY KEY AUTOINCREMENT,
 scope TEXT NOT NULL, account_id TEXT NOT NULL,
 folder TEXT NOT NULL, validity INTEGER NOT NULL, uid INTEGER NOT NULL,
 action TEXT NOT NULL, target TEXT NOT NULL, created INTEGER NOT NULL,
 failed INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT ''
 );
 CREATE INDEX by_operation_scope ON operations(scope, seq);
 CREATE TABLE drafts (
 id TEXT PRIMARY KEY,
 position INTEGER NOT NULL,
 account_id TEXT NOT NULL,
 sender_id TEXT NOT NULL,
 account_signature TEXT NOT NULL,
 sender_signature TEXT NOT NULL,
 mode TEXT NOT NULL,
 in_reply_to TEXT NOT NULL DEFAULT '',
 to_addr TEXT NOT NULL DEFAULT '',
 cc TEXT NOT NULL DEFAULT '',
 bcc TEXT NOT NULL DEFAULT '',
 subject TEXT NOT NULL DEFAULT '',
 body TEXT NOT NULL DEFAULT '',
 inline_origin INTEGER NOT NULL DEFAULT 0,
 attachments BLOB NOT NULL,
 created INTEGER NOT NULL,
 updated INTEGER NOT NULL
 );
 CREATE INDEX by_draft_account ON drafts(account_id, position DESC);
 CREATE INDEX by_draft_position ON drafts(position DESC);
 PRAGMA user_version=6;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Changing a password or display name preserves the cache. Repointing
// an account to another server or login must never reuse its UIDs.
func Scope(a mc.Account) string {
	b, _ := json.Marshal([]string{a.ID, a.Incoming.Host, a.Incoming.Port, a.Incoming.Username})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type Page struct {
	Folders       []mc.Folder
	Items         []mc.Summary
	More          bool
	Validity      uint32
	UIDNext       imap.UID
	HighestModSeq uint64
}

func (c *Cache) Folders(ctx context.Context, a mc.Account) ([]mc.Folder, error) {
	var data []byte
	err := c.db.QueryRowContext(ctx, "SELECT data FROM folders WHERE scope=?", Scope(a)).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var folders []mc.Folder
	if err := json.Unmarshal(data, &folders); err != nil {
		return nil, err
	}
	return folders, nil
}

// SaveFolders stores the latest folder list without touching cached pages.
func (c *Cache) SaveFolders(ctx context.Context, a mc.Account, folders []mc.Folder) error {
	data, err := json.Marshal(folders)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, "INSERT INTO folders(scope,data) VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET data=excluded.data", Scope(a), data)
	return err
}

func (c *Cache) Load(ctx context.Context, a mc.Account, folder string, offset, limit int) (Page, error) {
	var p Page
	var data []byte
	var err error
	if p.Folders, err = c.Folders(ctx, a); err != nil {
		return p, err
	}
	key := Scope(a)
	err = c.db.QueryRowContext(ctx, "SELECT more FROM mailboxes WHERE scope=? AND folder=?", key, folder).Scan(&p.More)
	if err != nil {
		return p, err
	}
	rows, err := c.db.QueryContext(ctx, "SELECT summary,hash IS NOT NULL,preview,has_attachments FROM messages WHERE scope=? AND folder=? ORDER BY uid DESC LIMIT ? OFFSET ?", key, folder, limit+1, offset)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(p.Items) == limit {
			p.More = true
			break
		}
		var s mc.Summary
		var cached bool
		var hasAttachments bool
		if err = rows.Scan(&data, &cached, &s.Preview, &hasAttachments); err != nil {
			return p, err
		}
		if err = json.Unmarshal(data, &s); err != nil {
			return p, err
		}
		s.Cached = cached
		s.HasAttachments = hasAttachments
		p.Items = append(p.Items, s)
	}
	return p, rows.Err()
}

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
	var rowValidity, uidNext uint32
	var modSeq uint64
	rowFound := true
	err = c.db.QueryRowContext(ctx, "SELECT validity,uid_next,highest_modseq FROM folder_sync WHERE scope=? AND folder=?", key, folder).Scan(&rowValidity, &uidNext, &modSeq)
	if errors.Is(err, sql.ErrNoRows) {
		rowFound = false
	} else if err != nil {
		return state, false, err
	}
	rows, err := c.db.QueryContext(ctx, "SELECT validity,uid FROM messages WHERE scope=? AND folder=? ORDER BY uid", key, folder)
	if err != nil {
		return state, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var validity, uid uint32
		if err = rows.Scan(&validity, &uid); err != nil {
			return state, false, err
		}
		if len(state.UIDs) == 0 {
			state.Validity = validity
		} else if state.Validity != validity {
			return mc.SyncState{}, false, nil
		}
		state.UIDs = append(state.UIDs, imap.UID(uid))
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
		state.UIDNext = imap.UID(uidNext)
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

func (c *Cache) Update(ctx context.Context, a mc.Account, folder string, s mc.Summary, removed bool) error {
	if removed {
		_, err := c.db.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=?", Scope(a), folder, s.Validity, s.UID)
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, "UPDATE messages SET summary=?,summary_search=? WHERE scope=? AND folder=? AND validity=? AND uid=?", data, summarySearch(s), Scope(a), folder, s.Validity, s.UID)
	return err
}
