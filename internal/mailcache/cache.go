package mailcache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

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

// LoadFolder restores every locally stored summary. More then refers only
// to older messages still on the server.
func (c *Cache) LoadFolder(ctx context.Context, a mc.Account, folder string) (Page, error) {
	return c.Load(ctx, a, folder, 0, -1)
}

// Load reads a local page. A negative limit reads all remaining summaries.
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
	rowLimit := -1 // SQLite LIMIT -1 has no upper bound.
	if limit >= 0 {
		rowLimit = limit + 1
	}
	rows, err := c.db.QueryContext(ctx, `SELECT summary,hash IS NOT NULL,preview,has_attachments,
 CASE WHEN instr(summary_search,'(via github)')>0 OR instr(summary_search,'notifications@github.com')>0
 THEN COALESCE(substr(body_search, NULLIF(instr(body_search,'github link:'),0),512),'') ELSE '' END
 FROM messages WHERE scope=? AND folder=? ORDER BY uid DESC LIMIT ? OFFSET ?`, key, folder, rowLimit, offset)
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
		var discussionLink string
		if err = rows.Scan(&data, &cached, &s.Preview, &hasAttachments, &discussionLink); err != nil {
			return p, err
		}
		if err = json.Unmarshal(data, &s); err != nil {
			return p, err
		}
		s.Cached = cached
		s.HasAttachments = hasAttachments
		s.Discussion = mc.GitHubDiscussion(s.From, discussionLink)
		p.Items = append(p.Items, s)
	}
	return p, rows.Err()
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
