// Package storage stores IMAP snapshots and pending sent copies. It never stores credentials.
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

type Cache struct {
	decoded decodedLRU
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
	if err = initSchema(db); err == nil {
		// Grants belong to a message, never to the shared MIME object.
		_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS account_scopes (
 account_id TEXT NOT NULL, scope TEXT NOT NULL, sent_scope TEXT NOT NULL,
 PRIMARY KEY(account_id,scope,sent_scope)
 ) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS by_local_id ON messages(scope,validity,uid);
 CREATE TABLE IF NOT EXISTS remote_ids (
 local INTEGER PRIMARY KEY CHECK(local BETWEEN 1 AND 4294967295),
 scope TEXT NOT NULL, remote TEXT NOT NULL, UNIQUE(scope,remote)
 );

 CREATE TABLE IF NOT EXISTS gmail_imap_pages (
 scope TEXT NOT NULL,folder TEXT NOT NULL,source TEXT NOT NULL,validity INTEGER NOT NULL,
 depth INTEGER NOT NULL,more INTEGER NOT NULL, PRIMARY KEY(scope,folder)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS gmail_imap_operations (
 seq INTEGER PRIMARY KEY REFERENCES operations(seq) ON DELETE CASCADE, remote TEXT NOT NULL
 );
 CREATE TABLE IF NOT EXISTS graph_sync (
 scope TEXT NOT NULL, folder TEXT NOT NULL, cursor TEXT NOT NULL, next_page TEXT NOT NULL,
 PRIMARY KEY(scope,folder)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS graph_pending (
 scope TEXT NOT NULL, folder TEXT NOT NULL, uid INTEGER NOT NULL,
 PRIMARY KEY(scope,folder,uid),
 FOREIGN KEY(scope,folder) REFERENCES graph_sync(scope,folder) ON DELETE CASCADE
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS gmail_history (
 scope TEXT PRIMARY KEY, cursor TEXT NOT NULL, validity INTEGER NOT NULL
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS gmail_pages (
 scope TEXT NOT NULL REFERENCES gmail_history(scope) ON DELETE CASCADE,
 folder TEXT NOT NULL, next_page TEXT NOT NULL, PRIMARY KEY(scope,folder)
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS gmail_labels (
 scope TEXT NOT NULL, folder TEXT NOT NULL DEFAULT '' CHECK(folder=''),
 validity INTEGER NOT NULL, uid INTEGER NOT NULL, label TEXT NOT NULL,
 PRIMARY KEY(scope,label,uid),
 FOREIGN KEY(scope,folder,validity,uid) REFERENCES messages(scope,folder,validity,uid) ON DELETE CASCADE
 ) WITHOUT ROWID;
 CREATE INDEX IF NOT EXISTS gmail_by_message ON gmail_labels(scope,uid);
 CREATE TABLE IF NOT EXISTS image_grants (
 scope TEXT NOT NULL, folder TEXT NOT NULL, validity INTEGER NOT NULL, uid INTEGER NOT NULL,
 PRIMARY KEY(scope,folder,validity,uid),
 FOREIGN KEY(scope,folder,validity,uid) REFERENCES messages(scope,folder,validity,uid) ON DELETE CASCADE
 ) WITHOUT ROWID;
 CREATE TRIGGER IF NOT EXISTS clear_image_grant AFTER UPDATE OF hash ON messages
 WHEN OLD.hash IS NOT NEW.hash
 BEGIN
 DELETE FROM image_grants WHERE scope=OLD.scope AND folder=OLD.folder AND validity=OLD.validity AND uid=OLD.uid;
 END;`)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Cache{db: db, root: dir, limits: map[string]int64{}}, nil
}
func (c *Cache) Close() error { return c.db.Close() }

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
