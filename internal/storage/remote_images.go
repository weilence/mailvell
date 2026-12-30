package storage

import (
	"context"
	"time"

	"github.com/weilence/mailvell/internal/account"
)

// Only a scoped digest is stored. The existing database VFS also protects
// this table and its WAL in encrypted profiles.
func (c *Cache) ReadRemoteImage(ctx context.Context, scope, url string) (meta, data []byte, err error) {
	err = c.db.QueryRowContext(ctx, "SELECT meta,data FROM remote_images WHERE scope=? AND id=?", scope, digest([]byte(url))).Scan(&meta, &data)
	if err == nil {
		_, _ = c.db.ExecContext(ctx, "UPDATE remote_images SET touched=? WHERE scope=? AND id=?", time.Now().UnixNano(), scope, digest([]byte(url)))
	}
	return
}

func (c *Cache) WriteRemoteImage(ctx context.Context, scope, url string, meta, data []byte, epoch uint64) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if c.ImageEpoch() != epoch {
		return context.Canceled
	}
	id := digest([]byte(url))
	if len(data) == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM remote_images WHERE scope=? AND id=?", scope, id)
	} else {
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO remote_images(scope,id,meta,data,touched) VALUES(?,?,?,?,?)", scope, id, meta, data, time.Now().UnixNano())
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM remote_images WHERE rowid IN (
 SELECT rid FROM (SELECT rowid rid, sum(length(meta)+length(data)) OVER (ORDER BY touched DESC,rowid DESC) used,
 row_number() OVER (ORDER BY touched DESC,rowid DESC) n FROM remote_images)
 WHERE used>? OR n>4096)`, 128<<20)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Cache) ImageEpoch() uint64 { return c.imageEpoch.Load() }

const accountImages = " FROM remote_images WHERE scope=? OR scope IN (SELECT scope FROM account_scopes WHERE account_id=?)"

func (c *Cache) RemoteImageUsage(ctx context.Context, a account.Account) (int64, error) {
	var size int64
	err := c.db.QueryRowContext(ctx, "SELECT coalesce(sum(length(data)+length(meta)),0)"+accountImages, Scope(a), a.ID).Scan(&size)
	return size, err
}
func (c *Cache) ClearRemoteImages(ctx context.Context, a account.Account) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE"+accountImages, Scope(a), a.ID); err != nil {
		return err
	}
	c.imageEpoch.Add(1)
	return tx.Commit()
}
