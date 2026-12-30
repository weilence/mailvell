package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// Changing a password or display name preserves the cache. Repointing
// an account to another server or login must never reuse its UIDs.
func Scope(a account.Account) string {
	parts := []string{a.ID, a.Incoming.Host, a.Incoming.Port, a.Incoming.Username}
	if a.Protocol() != account.IMAP {
		parts = []string{a.ID, string(a.Protocol()), a.Email}
	}
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type Page struct {
	// HasBaseline is set on read when this folder has its own saved page.
	HasBaseline      bool
	Reset            bool
	Cursor, NextPage string
	Folders          []mail.Folder
	Items            []mail.Summary
	More             bool
	Validity         uint32
	UIDNext          mail.LocalID
	HighestModSeq    uint64
}

func (c *Cache) Folders(ctx context.Context, a account.Account) ([]mail.Folder, error) {
	var data []byte
	err := c.db.QueryRowContext(ctx, "SELECT data FROM folders WHERE scope=?", Scope(a)).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var folders []mail.Folder
	if err := json.Unmarshal(data, &folders); err != nil {
		return nil, err
	}
	return folders, nil
}

// SaveFolders stores the latest folder list without touching cached pages.
func (c *Cache) SaveFolders(ctx context.Context, a account.Account, folders []mail.Folder) error {
	data, err := json.Marshal(folders)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, "INSERT INTO folders(scope,data) VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET data=excluded.data", Scope(a), data)
	return err
}

// LoadFolder restores every locally stored summary. More then refers only
// to older messages still on the server.
func (c *Cache) LoadFolder(ctx context.Context, a account.Account, folder string) (Page, error) {
	return c.Load(ctx, a, folder, 0, -1)
}

// Load reads a local page. A negative limit reads all remaining summaries.
func (c *Cache) Load(ctx context.Context, a account.Account, folder string, offset, limit int) (Page, error) {
	var p Page
	var data []byte
	var err error
	if p.Folders, err = c.Folders(ctx, a); err != nil {
		return p, err
	}
	key := Scope(a)
	shared, err := usesLabels(ctx, c.db, a)
	if err != nil {
		return p, err
	}
	query := "SELECT more FROM mailboxes WHERE scope=? AND folder=?"
	switch a.Protocol() {
	case account.Graph:
		query = "SELECT next_page<>'' FROM graph_sync WHERE scope=? AND folder=?"
	case account.Gmail:
		query = "SELECT next_page<>'' FROM gmail_pages WHERE scope=? AND folder=?"
	case account.IMAP:
		if shared {
			query = "SELECT more FROM gmail_imap_pages WHERE scope=? AND folder=?"
		}
	}
	err = c.db.QueryRowContext(ctx, query, key, folder).Scan(&p.More)
	p.HasBaseline = err == nil
	// Shared views can contain messages from another folder before their first page.
	if err != nil && !(shared && errors.Is(err, sql.ErrNoRows)) {
		return p, err
	}
	rowLimit := -1 // SQLite LIMIT -1 has no upper bound.
	if limit >= 0 {
		rowLimit = limit + 1
	}
	rows, err := c.db.QueryContext(ctx, `SELECT summary,hash IS NOT NULL,preview,has_attachments
 FROM messages WHERE `+folderFilter(shared)+` ORDER BY `+mailboxOrder(shared)+` LIMIT ? OFFSET ?`, key, folder, rowLimit, offset)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(p.Items) == limit {
			p.More = true
			break
		}
		var s mail.Summary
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

func (c *Cache) Update(ctx context.Context, a account.Account, folder string, s mail.Summary, removed bool) error {
	if a.Protocol() != account.IMAP {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if removed && a.Protocol() == account.Graph {
			if err = removeGraphRow(ctx, tx, Scope(a), folder, s.UID); err != nil {
				return err
			}
		} else if removed {
			if err = applyOperationTx(ctx, tx, Operation{Scope: Scope(a), Folder: folder, Validity: s.Validity, UID: s.UID, Action: ActionRemoveLabel, Target: folder}); err != nil {
				return err
			}
		} else if err = putSharedSummary(ctx, tx, Scope(a), s); err != nil {
			return err
		}
		return tx.Commit()
	}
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

// RememberScope retains ownership of isolated caches across server and protocol edits.
func (c *Cache) RememberScope(ctx context.Context, a account.Account) error {
	_, err := c.db.ExecContext(ctx, "INSERT OR IGNORE INTO account_scopes(account_id,scope,sent_scope) VALUES(?,?,?)", a.ID, Scope(a), sentScope(a))
	return err
}

// DeleteAccountCache keeps drafts and only releases bodies after their last reference.
func (c *Cache) DeleteAccountCache(ctx context.Context, a account.Account) error {
	c.files.Lock()
	defer c.files.Unlock()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// gmail_labels, gmail_pages and image_grants cascade from their parents.
	for _, table := range []string{"messages", "folders", "mailboxes", "folder_sync", "remote_ids", "gmail_imap_pages", "gmail_history", "graph_sync", "remote_images"} {
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE scope=? OR scope IN (SELECT scope FROM account_scopes WHERE account_id=?)", Scope(a), a.ID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM account_scopes WHERE account_id=?", a.ID); err != nil {
		return err
	}
	c.imageEpoch.Add(1)
	if err = tx.Commit(); err != nil {
		return err
	}
	return c.trim(ctx)
}
