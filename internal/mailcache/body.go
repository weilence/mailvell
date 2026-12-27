package mailcache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/klauspost/compress/zstd"
	mc "github.com/weilence/mailvell/internal/mailcore"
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

func (c *Cache) PutBody(ctx context.Context, a mc.Account, folder string, s mc.Summary, raw []byte) error {
	if len(raw) == 0 || len(raw) > mc.MaxMessageSize {
		return errors.New("invalid message size")
	}
	preview, hasAttachments, bodySearch := "", false, ""
	if msg, err := mc.DecodeMessage(s, raw); err == nil {
		preview = mc.PreviewText(msg.Body)
		hasAttachments = len(msg.Attachments) > 0
		bodySearch = NormalizeSearch(msg.Body)
	}
	hash := digest(raw)
	path, err := c.path(hash)
	if err != nil {
		return err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return err
	}
	data := enc.EncodeAll(raw, nil)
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

func (c *Cache) Body(ctx context.Context, a mc.Account, folder string, s mc.Summary) ([]byte, error) {
	c.files.Lock()
	defer c.files.Unlock()
	var hash string
	err := c.db.QueryRowContext(ctx, "SELECT hash FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=? AND hash IS NOT NULL", Scope(a), folder, s.Validity, s.UID).Scan(&hash)
	if err != nil {
		return nil, err
	}
	path, err := c.path(hash)
	if err != nil {
		return nil, err
	}
	raw, err := readObject(path)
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
	_, _ = c.db.ExecContext(ctx, "UPDATE objects SET touched=? WHERE hash=?", time.Now().UnixNano(), hash)
	return raw, nil
}

func readObject(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	b, err := io.ReadAll(io.LimitReader(dec, mc.MaxMessageSize+1))
	if len(b) > mc.MaxMessageSize {
		return nil, errors.New("oversize cached message")
	}
	return b, err
}

// Evict unreferenced and least recently opened bodies, never summaries.
// The foreign key clears every reference to a shared object in one step.
func (c *Cache) trim(ctx context.Context) error {
	var total int64
	if err := c.db.QueryRowContext(ctx, "SELECT COALESCE(sum(size),0) FROM objects").Scan(&total); err != nil {
		return err
	}
	for {
		var hash string
		var size int64
		err := c.db.QueryRowContext(ctx, `SELECT hash,size FROM objects
 WHERE ? OR NOT EXISTS (SELECT 1 FROM messages WHERE messages.hash=objects.hash)
 ORDER BY touched LIMIT 1`, total > c.quota).Scan(&hash, &size)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		path, err := c.path(hash)
		if err != nil {
			return err
		}
		if _, err = c.db.ExecContext(ctx, "DELETE FROM objects WHERE hash=?", hash); err != nil {
			return err
		}
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		total -= size
	}
}
func (c *Cache) Message(ctx context.Context, a mc.Account, folder string, s mc.Summary) (mc.Message, error) {
	raw, err := c.Body(ctx, a, folder, s)
	if err != nil {
		return mc.Message{}, err
	}
	s.Cached = true
	return mc.DecodeMessage(s, raw)
}
