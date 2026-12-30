// Package storage stores IMAP snapshots and pending sent copies. It never stores credentials.
package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"
	"github.com/weilence/mailvell/internal/vault"
)

type Cache struct {
	imageEpoch atomic.Uint64
	keys       *vault.Keys
	decoded    decodedLRU
	db         *sql.DB
	root       string
	files      sync.Mutex
	limitMu    sync.RWMutex
	limits     map[string]int64
}

func DefaultDir() (string, error) {
	d, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "Mailvell", vault.Directory), nil
}

var ErrSchema = errors.New("缓存版本不兼容，请核对命令行与桌面应用的版本")

// OpenCurrent keeps incompatible caches (including unsaved sent copies and
// local drafts) separate from this build's index and message files.
func OpenCurrent(dir string, keys *vault.Keys) (*Cache, error) {
	separate := filepath.Join(dir, "cache-v6")
	if _, err := os.Stat(filepath.Join(separate, "mail.db")); err == nil {
		return Open(separate, keys)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	c, err := Open(dir, keys)
	if errors.Is(err, ErrSchema) {
		return Open(separate, keys)
	}
	return c, err
}

func fileURI(path string) string {
	return "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

func setDBKey(conn *sqlite3.Conn, keys *vault.Keys) error {
	if !keys.IsPlain() {
		if err := conn.Exec("PRAGMA hexkey='" + keys.DatabaseKey() + "'"); err != nil {
			return vault.ErrLocked
		}
	}
	return nil
}

func openDatabase(dir string, keys *vault.Keys) (*sql.DB, error) {
	return connect(dir, keys, "rwc")
}

// OpenExisting opens the selected database without creating a file, running
// schema initialization or changing the journal mode.
func OpenExisting(dir string, keys *vault.Keys, readOnly bool) (*Cache, error) {
	separate := filepath.Join(dir, "cache-v6")
	if _, err := os.Stat(filepath.Join(separate, "mail.db")); err == nil {
		dir = separate
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	db, err := connect(dir, keys, mode)
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil && version != 6 {
		err = ErrSchema
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Cache{keys: keys, db: db, root: dir, limits: map[string]int64{}}, nil
}

func connect(dir string, keys *vault.Keys, mode string) (*sql.DB, error) {
	if keys == nil {
		return nil, vault.ErrLocked
	}
	if mode == "rwc" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	path, err := filepath.Abs(filepath.Join(dir, "mail.db"))
	if err != nil {
		return nil, err
	}
	uri := fileURI(path) + "?_txlock=deferred&mode=" + mode
	if !keys.IsPlain() {
		uri += "&vfs=adiantum"
	}
	db, err := driver.Open(uri, func(conn *sqlite3.Conn) error {
		// Apply on every physical connection. Keep the key out of URIs and errors.
		if err := setDBKey(conn, keys); err != nil {
			return err
		}
		return conn.Exec("PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON; PRAGMA temp_store=MEMORY")
	})
	if err != nil {
		return nil, err
	}
	// Serialize short metadata operations. No connection is held while
	// waiting for IMAP or compressing a message.
	db.SetMaxOpenConns(1)
	return db, nil
}

func Open(dir string, keys *vault.Keys) (*Cache, error) {
	db, err := openDatabase(dir, keys)
	if err != nil {
		return nil, err
	}
	if err = initSchema(db); err == nil {
		// Grants belong to a message, never to the shared MIME object.
		_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS remote_images (
 scope TEXT NOT NULL, id TEXT NOT NULL, meta BLOB NOT NULL, data BLOB NOT NULL,
 touched INTEGER NOT NULL, UNIQUE(scope,id)
 );
 CREATE INDEX IF NOT EXISTS remote_image_age ON remote_images(touched);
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
	return &Cache{keys: keys, db: db, root: dir, limits: map[string]int64{}}, nil
}
func (c *Cache) Close() error { return c.db.Close() }

func initSchema(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v != 0 && v != 6 {
		return fmt.Errorf("%w %d", ErrSchema, v)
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
		return fmt.Errorf("%w %d", ErrSchema, v)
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
