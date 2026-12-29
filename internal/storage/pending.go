package storage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// A pending copy has already passed SMTP DATA. It is never eligible for
// submission again. Keep the bytes outside the evictable message cache.
type Pending struct {
	ID       string
	Account  account.Account
	Identity account.Identity
}

// HasPendingWork includes failed operations and sent copies awaiting archival.
func (c *Cache) HasPendingWork(ctx context.Context, a account.Account) (bool, error) {
	var pending bool
	err := c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM operations WHERE account_id=?)
 OR EXISTS(SELECT 1 FROM pending_sent WHERE scope=? OR scope IN (SELECT sent_scope FROM account_scopes WHERE account_id=?))`, a.ID, sentScope(a), a.ID).Scan(&pending)
	return pending, err
}

func sentScope(a account.Account) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(Scope(a)+"\x00"+a.Email)))
}

// SameSentMailbox applies the durable archive scope to session-only copies too.
func SameSentMailbox(original, current account.Account) bool {
	return sentScope(original) == sentScope(current)
}

func (c *Cache) QueueSent(ctx context.Context, a account.Account, i account.Identity, raw []byte) (string, error) {
	id := mc.NewID()
	_, err := c.db.ExecContext(ctx, "INSERT INTO pending_sent VALUES(?,?,?,?,?)", id, sentScope(a), i.ID, time.Now().UnixNano(), raw)
	if err != nil {
		return "", err
	}
	return id, nil
}
func (c *Cache) PendingSent(ctx context.Context, cfg mc.Config) ([]Pending, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT id,scope,identity_id FROM pending_sent ORDER BY created")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pending
	for rows.Next() {
		var id, k, identity string
		if err = rows.Scan(&id, &k, &identity); err != nil {
			return nil, err
		}
		for _, a := range cfg.Accounts {
			if sentScope(a) != k {
				continue
			}
			for _, i := range cfg.Senders(a) {
				if i.AccountID == a.ID && i.ID == identity {
					out = append(out, Pending{id, a, i})
					break
				}
			}
		}
	}
	return out, rows.Err()
}
func (c *Cache) SentBytes(ctx context.Context, id string, a account.Account, i account.Identity) ([]byte, error) {
	var raw []byte
	err := c.db.QueryRowContext(ctx, "SELECT raw FROM pending_sent WHERE id=? AND scope=? AND identity_id=?", id, sentScope(a), i.ID).Scan(&raw)
	return raw, err
}
func (c *Cache) FinishSent(ctx context.Context, id string) error {
	_, err := c.db.ExecContext(ctx, "DELETE FROM pending_sent WHERE id=?", id)
	return err
}
