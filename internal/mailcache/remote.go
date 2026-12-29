package mailcache

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/weilence/mailvell/internal/mailcore"
)

// TransientIDs keeps online reading available when SQLite can't open.
// The app disables offline operations and session restore in that case.
type TransientIDs struct {
	mu   sync.Mutex
	keys map[remoteKey]uint32
	ids  []remoteKey
}

type remoteKey struct{ scope, id string }

func (t *TransientIDs) LocalID(ctx context.Context, a mailcore.Account, id string) (uint32, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := remoteKey{Scope(a), id}
	if t.keys == nil {
		t.keys = make(map[remoteKey]uint32)
	}
	if t.keys[key] == 0 {
		t.ids = append(t.ids, key)
		t.keys[key] = uint32(len(t.ids))
	}
	return t.keys[key], ctx.Err()
}
func (t *TransientIDs) RemoteID(ctx context.Context, a mailcore.Account, local uint32) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if local == 0 || uint64(local) > uint64(len(t.ids)) || t.ids[local-1].scope != Scope(a) {
		return "", mailcore.ErrInvalidTarget
	}
	return t.ids[local-1].id, ctx.Err()
}

// Never recycle a numeric key: a move can remove the last message row before
// the offline queue is replayed. IDs are shared by all labels of an account.
func (c *Cache) LocalID(ctx context.Context, a mailcore.Account, remote string) (uint32, error) {
	if remote == "" {
		return 0, mailcore.ErrInvalidTarget
	}
	scope := Scope(a)
	var local uint32
	err := c.db.QueryRowContext(ctx, "SELECT local FROM remote_ids WHERE scope=? AND remote=?", scope, remote).Scan(&local)
	if errors.Is(err, sql.ErrNoRows) {
		err = c.db.QueryRowContext(ctx, `INSERT INTO remote_ids(scope,remote) VALUES(?,?)
 ON CONFLICT(scope,remote) DO UPDATE SET remote=excluded.remote RETURNING local`, scope, remote).Scan(&local)
	}
	return local, err
}

func (c *Cache) RemoteID(ctx context.Context, a mailcore.Account, local uint32) (string, error) {
	var id string
	err := c.db.QueryRowContext(ctx, "SELECT remote FROM remote_ids WHERE scope=? AND local=?", Scope(a), local).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", mailcore.ErrInvalidTarget
	}
	return id, err
}

func (c *Cache) PageToken(ctx context.Context, a mailcore.Account, folder string) (string, error) {
	if a.Protocol() == mailcore.IMAP {
		return "", nil
	}
	var token string
	err := c.db.QueryRowContext(ctx, "SELECT next_page FROM remote_sync WHERE scope=? AND folder=?", Scope(a), folder).Scan(&token)
	return token, err
}

func saveCursor(ctx context.Context, tx *sql.Tx, key, folder, cursor, next string, first bool) error {
	if !first {
		_, err := tx.ExecContext(ctx, "UPDATE remote_sync SET next_page=? WHERE scope=? AND folder=?", next, key, folder)
		return err
	}
	if cursor == "" {
		return errors.New("missing remote sync cursor")
	}
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO remote_sync(scope,folder,cursor,next_page) VALUES(?,?,?,?)", key, folder, cursor, next)
	return err
}

func mailboxOrder(a mailcore.Account) string {
	if a.Protocol() == mailcore.IMAP {
		return "uid DESC"
	}
	return "json_extract(summary,'$.ReceivedAt') DESC,uid DESC"
}
