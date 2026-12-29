package mailcache

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/protocol"
)

// TransientIDs keeps online reading available when SQLite can't open.
// The app disables offline operations and session restore in that case.
type TransientIDs struct {
	mu   sync.Mutex
	keys map[remoteKey]uint32
	ids  []remoteKey
}

type remoteKey struct{ scope, id string }

func (t *TransientIDs) LocalID(ctx context.Context, a account.Account, id string) (uint32, error) {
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
func (t *TransientIDs) RemoteID(ctx context.Context, a account.Account, local uint32) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if local == 0 || uint64(local) > uint64(len(t.ids)) || t.ids[local-1].scope != Scope(a) {
		return "", protocol.ErrInvalidTarget
	}
	return t.ids[local-1].id, ctx.Err()
}

// Never recycle a numeric key: a move can remove the last message row before
// the offline queue is replayed. IDs are shared by all labels of an account.
func (c *Cache) LocalID(ctx context.Context, a account.Account, remote string) (uint32, error) {
	if remote == "" {
		return 0, protocol.ErrInvalidTarget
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

func (c *Cache) RemoteID(ctx context.Context, a account.Account, local uint32) (string, error) {
	var id string
	err := c.db.QueryRowContext(ctx, "SELECT remote FROM remote_ids WHERE scope=? AND local=?", Scope(a), local).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", protocol.ErrInvalidTarget
	}
	return id, err
}

func (c *Cache) PageToken(ctx context.Context, a account.Account, folder string) (string, error) {
	if a.Protocol() == account.IMAP {
		return "", nil
	}
	var token string
	err := c.db.QueryRowContext(ctx, "SELECT next_page FROM gmail_pages WHERE scope=? AND folder=?", Scope(a), folder).Scan(&token)
	return token, err
}

func mailboxOrder(shared bool) string {
	if !shared {
		return "uid DESC"
	}
	return "json_extract(summary,'$.ReceivedAt') DESC,uid DESC"
}
