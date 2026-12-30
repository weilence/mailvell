package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func (c *Cache) path(hash string) (string, error) {
	if len(hash) != 64 {
		return "", errors.New("invalid message digest")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return "", err
	}
	return filepath.Join(c.root, "messages", hash[:2], hash[2:4], hash+".eml.zst"), nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mail-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (c *Cache) PutBody(ctx context.Context, a account.Account, folder string, s mail.Summary, raw []byte) error {
	_, err := c.PutReadBody(ctx, a, folder, s, raw, false)
	return err
}

// PutReadBody returns the identity of the displayed body for later image grants.
// Only explicit remote search hits may create missing index rows.
func (c *Cache) PutReadBody(ctx context.Context, a account.Account, folder string, s mail.Summary, raw []byte, search bool) (string, error) {
	if len(raw) == 0 || len(raw) > mail.MaxMessageSize {
		return "", errors.New("invalid message size")
	}
	hash := digest(raw)
	if err := c.putBody(ctx, a, folder, s, raw, hash, search); err != nil {
		return "", err
	}
	return hash, nil
}

func (c *Cache) putBody(ctx context.Context, a account.Account, folder string, s mail.Summary, raw []byte, hash string, search bool) error {
	preview, hasAttachments, bodySearch := "", false, ""
	if msg, err := codec.DecodeMessage(s, raw); err == nil {
		preview = codec.PreviewText(msg.Body)
		hasAttachments = len(msg.Attachments) > 0
		bodySearch = NormalizeSearch(msg.Body)
	}
	path, err := c.path(hash)
	if err != nil {
		return err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return err
	}
	data := c.keys.Seal("message/"+hash, enc.EncodeAll(raw, nil))
	enc.Close()
	c.files.Lock()
	defer c.files.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Publish a complete immutable object before making it reachable in SQLite.
	// A cancelled page may no longer own this UID. Don't orphan a new file
	// if the index transaction fails after publication.
	var exists bool
	if err = c.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM objects WHERE hash=?)", hash).Scan(&exists); err != nil {
		return err
	}
	if err = writeAtomic(path, data); err != nil {
		return err
	}
	committed := false
	if !exists {
		defer func() {
			if !committed {
				var referenced bool
				if c.db.QueryRow("SELECT EXISTS(SELECT 1 FROM objects WHERE hash=?)", hash).Scan(&referenced) == nil && !referenced {
					_ = os.Remove(path)
				}
			}
		}()
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO objects VALUES(?,?,?) ON CONFLICT(hash)
 DO UPDATE SET size=excluded.size,touched=excluded.touched`, hash, len(data), time.Now().UnixNano())
	if err != nil {
		return err
	}
	source := folder
	folder = messageFolder(a, folder, s)
	// A remote search can open a message outside the synchronized pages.
	if search && s.RemoteID != "" && a.Protocol() == account.Gmail {
		data, e := json.Marshal(s)
		if e != nil {
			return e
		}
		inserted, e := tx.ExecContext(ctx, `INSERT OR IGNORE INTO messages(scope,folder,validity,uid,summary,summary_search)
 SELECT scope,?,?,local,?,? FROM remote_ids WHERE scope=? AND local=? AND remote=?
 AND NOT EXISTS (SELECT 1 FROM operations WHERE scope=? AND folder=? AND uid=? AND action='move')`,
			folder, s.Validity, data, summarySearch(s), Scope(a), s.UID, s.RemoteID, Scope(a), source, s.UID)
		if e != nil {
			return e
		}
		if n, e := inserted.RowsAffected(); e != nil {
			return e
		} else if n == 1 {
			if e = indexViews(ctx, tx, Scope(a), s); e != nil {
				return e
			}
		}
	}
	res, err := tx.ExecContext(ctx, "UPDATE messages SET hash=?, preview=?, has_attachments=?, body_search=? WHERE scope=? AND folder=? AND validity=? AND uid=?", hash, preview, hasAttachments, bodySearch, Scope(a), folder, s.Validity, s.UID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return c.trim(ctx)
}

func (c *Cache) GrantImages(ctx context.Context, a account.Account, folder string, s mail.Summary, hash string) error {
	folder = messageFolder(a, folder, s)
	res, err := c.db.ExecContext(ctx, `INSERT OR REPLACE INTO image_grants(scope,folder,validity,uid)
 SELECT scope,folder,validity,uid FROM messages
 WHERE scope=? AND folder=? AND validity=? AND uid=? AND hash=?`, Scope(a), folder, s.Validity, s.UID, hash)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func (c *Cache) Body(ctx context.Context, a account.Account, folder string, s mail.Summary) ([]byte, error) {
	c.files.Lock()
	defer c.files.Unlock()
	k, _, err := c.bodyRef(ctx, a, folder, s)
	if err != nil {
		return nil, err
	}
	return c.loadObject(ctx, k.hash)
}

func (c *Cache) bodyRef(ctx context.Context, a account.Account, folder string, s mail.Summary) (decodedKey, bool, error) {
	folder = messageFolder(a, folder, s)
	k := decodedKey{scope: Scope(a), folder: folder, validity: s.Validity, uid: uint32(s.UID)}
	var allowed bool
	err := c.db.QueryRowContext(ctx, `SELECT m.hash, g.uid IS NOT NULL FROM messages m LEFT JOIN image_grants g USING(scope,folder,validity,uid)
 WHERE m.scope=? AND m.folder=? AND m.validity=? AND m.uid=? AND m.hash IS NOT NULL`, k.scope, folder, s.Validity, s.UID).Scan(&k.hash, &allowed)
	return k, allowed, err
}

func (c *Cache) touch(ctx context.Context, hash string) {
	_, _ = c.db.ExecContext(ctx, "UPDATE objects SET touched=? WHERE hash=?", time.Now().UnixNano(), hash)
}

// The caller holds files across the index lookup and object read so Trim
// cannot unlink a foreground read between those two steps.
func (c *Cache) loadObject(ctx context.Context, hash string) ([]byte, error) {
	path, err := c.path(hash)
	if err != nil {
		return nil, err
	}
	raw, err := c.readObjectLimit(path, hash, mail.MaxMessageSize)
	if err != nil || digest(raw) != hash {
		if err == nil {
			err = errors.New("cached message checksum mismatch")
		}
		if !errors.Is(err, os.ErrPermission) {
			if _, dropErr := c.db.ExecContext(ctx, "DELETE FROM objects WHERE hash=?", hash); dropErr == nil {
				_ = os.Remove(path)
			}
		}
		return nil, err
	}
	c.touch(ctx, hash)
	return raw, nil
}

func (c *Cache) readObjectLimit(path, hash string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Bound the ciphertext before allocating for authentication. Leave
	// headroom for Zstandard framing, incompressible input and the AEAD.
	maxSize := int64(limit + (1 << 20))
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSize {
		return nil, errors.New("oversize encrypted message")
	}
	compressed, err := c.keys.Open("message/"+hash, data)
	if err != nil {
		return nil, err
	}
	dec, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	b, err := io.ReadAll(io.LimitReader(dec, int64(limit)+1))
	if len(b) > limit {
		return nil, errors.New("oversize cached message")
	}
	return b, err
}

// Usage returns the compressed bytes of the distinct body objects referenced
// by the account. A shared object counts once for every account using it.
func (c *Cache) Usage(ctx context.Context, a account.Account) (int64, error) {
	var used int64
	err := c.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(o.size),0) FROM objects o
 WHERE o.hash IN (SELECT hash FROM messages WHERE scope=? AND hash IS NOT NULL)`, Scope(a)).Scan(&used)
	return used, err
}

// Trim enforces every account's body budget and removes objects that no
// message references anymore.
func (c *Cache) Trim(ctx context.Context) error {
	c.files.Lock()
	defer c.files.Unlock()
	return c.trim(ctx)
}

// trim evicts unreferenced and least recently opened bodies, never summaries.
// Each account is measured separately; evicting for one account only clears
// that account's references, and a shared object is deleted once its last
// reference is gone. Database changes commit together before files are removed.
func (c *Cache) trim(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var remove []string
	schedule := func(hash string) error {
		path, err := c.path(hash)
		if err != nil {
			return err
		}
		remove = append(remove, path)
		return nil
	}

	// Objects without any reference are leftovers from removed or resynced
	// messages; they belong to no account budget.
	var orphans []string
	rows, err := tx.QueryContext(ctx, `SELECT o.hash FROM objects o
 WHERE NOT EXISTS (SELECT 1 FROM messages m WHERE m.hash=o.hash)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			rows.Close()
			return err
		}
		orphans = append(orphans, hash)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, hash := range orphans {
		if _, err = tx.ExecContext(ctx, "DELETE FROM objects WHERE hash=?", hash); err != nil {
			return err
		}
		if err = schedule(hash); err != nil {
			return err
		}
	}

	var scopes []string
	rows, err = tx.QueryContext(ctx, `SELECT DISTINCT scope FROM messages WHERE hash IS NOT NULL`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var scope string
		if err = rows.Scan(&scope); err != nil {
			rows.Close()
			return err
		}
		scopes = append(scopes, scope)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	limits := c.limitsSnapshot()
	for _, scope := range scopes {
		limit := limits[scope]
		if limit <= 0 {
			limit = account.DefaultCacheLimit
		}
		var used int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(o.size),0) FROM objects o
 WHERE o.hash IN (SELECT hash FROM messages WHERE scope=? AND hash IS NOT NULL)`, scope).Scan(&used); err != nil {
			return err
		}
		for used > limit {
			var hash string
			var size int64
			err = tx.QueryRowContext(ctx, `SELECT o.hash,o.size FROM objects o
 WHERE o.hash IN (SELECT hash FROM messages WHERE scope=? AND hash IS NOT NULL)
 ORDER BY o.touched, o.hash LIMIT 1`, scope).Scan(&hash, &size)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE messages SET hash=NULL WHERE scope=? AND hash=?", scope, hash); err != nil {
				return err
			}
			var shared bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM messages WHERE hash=?)", hash).Scan(&shared); err != nil {
				return err
			}
			if !shared {
				if _, err = tx.ExecContext(ctx, "DELETE FROM objects WHERE hash=?", hash); err != nil {
					return err
				}
				if err = schedule(hash); err != nil {
					return err
				}
			}
			used -= size
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	var failures []error
	for _, path := range remove {
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
