package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// QueryMailbox selects one cached folder, or all indexed messages if Folder
// is empty. Shared views are tested by membership, not joined (no duplicates).
type QueryMailbox struct {
	Account       account.Account
	Folder        string
	ExcludeDrafts []string
}

type Position struct {
	Timestamp     int64 `json:"t,omitempty"`
	Scope, Folder string
	Validity, UID uint32
}

type Hit struct {
	Position
	Summary mail.Summary
}

type LocalQuery struct {
	Text, From, To, Subject string
	Target                  *Position
	Unread, HasAttachment   bool
	After, Before           *int64
	Limit                   int
	Cursor                  *Position
}

// Query merges authorized scopes into one page. The storage primary key
// breaks ties, so new mail at the front cannot shift subsequent pages.
func (c *Cache) Query(ctx context.Context, boxes []QueryMailbox, q LocalQuery) ([]Hit, error) {
	if q.Limit <= 0 {
		return nil, errors.New("invalid query limit")
	}
	if len(boxes) == 0 {
		return nil, nil
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var scopes []string
	var args []any
	for _, b := range boxes {
		shared, err := usesLabels(ctx, tx, b.Account)
		if err != nil {
			return nil, err
		}
		scope := Scope(b.Account)
		term := "scope=?"
		args = append(args, scope)
		if shared {
			term += " AND folder=''"
		} else {
			term += " AND folder<>''"
		}
		member := "folder=?"
		if shared {
			member = "EXISTS(SELECT 1 FROM gmail_labels g WHERE g.scope=messages.scope AND g.uid=messages.uid AND g.label=?)"
		}
		if b.Folder != "" {
			term += " AND " + member
			args = append(args, b.Folder)
		}
		for _, f := range b.ExcludeDrafts {
			term += " AND NOT (" + member + ")"
			args = append(args, f)
		}
		scopes = append(scopes, "("+term+")")
	}
	sql := "SELECT COALESCE(unixepoch(json_extract(summary,'$.Date')),0) AS stamp,scope,folder,validity,uid,summary,hash IS NOT NULL,has_attachments FROM messages WHERE (" + strings.Join(scopes, " OR ") + ")"
	sql, args = appendLocalFilters(sql, args, q)
	if target := q.Target; target != nil {
		sql += " AND (scope,folder,validity,uid)=(?,?,?,?)"
		args = append(args, target.Scope, target.Folder, target.Validity, target.UID)
	}
	if pos := q.Cursor; pos != nil {
		sql += " AND (stamp,scope,folder,validity,uid)<(?,?,?,?,?)"
		args = append(args, pos.Timestamp, pos.Scope, pos.Folder, pos.Validity, pos.UID)
	}
	sql += " ORDER BY stamp DESC,scope DESC,folder DESC,validity DESC,uid DESC LIMIT ?"
	rows, err := tx.QueryContext(ctx, sql, append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var raw []byte
		if err = rows.Scan(&h.Timestamp, &h.Scope, &h.Folder, &h.Validity, &h.UID, &raw, &h.Summary.Cached, &h.Summary.HasAttachments); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &h.Summary); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// Peek reads an immutable object without touching its LRU timestamp or
// attempting repairs. Eviction or an identity change invalidates this read.
func (c *Cache) Peek(ctx context.Context, h Hit) ([]byte, error) {
	lookup := func() (string, error) {
		var hash string
		err := c.db.QueryRowContext(ctx, "SELECT hash FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=? AND hash IS NOT NULL", h.Scope, h.Folder, h.Validity, h.UID).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			return "", os.ErrNotExist
		}
		return hash, err
	}
	hash, err := lookup()
	if err != nil {
		return nil, err
	}
	path, err := c.path(hash)
	if err != nil {
		return nil, err
	}
	raw, err := c.readObjectLimit(path, hash, mail.MaxMessageSize)
	if err != nil {
		return nil, err
	}
	if digest(raw) != hash {
		return nil, errors.New("invalid cached message")
	}
	current, err := lookup()
	if err != nil {
		return nil, err
	}
	if current != hash {
		return nil, os.ErrNotExist
	}
	return raw, nil
}

// Apply the same predicates to desktop result counts, pages and CLI queries.
func appendLocalFilters(sql string, args []any, q LocalQuery) (string, []any) {
	if text := NormalizeSearch(q.Text); text != "" {
		sql += ` AND (summary_search LIKE ? ESCAPE '\' OR body_search LIKE ? ESCAPE '\')`
		pattern := likePattern(text)
		args = append(args, pattern, pattern)
	}
	for _, f := range []struct{ name, value string }{{"From", q.From}, {"To", q.To}, {"Subject", q.Subject}} {
		if f.value != "" {
			sql += " AND json_extract(summary,'$." + f.name + "') LIKE ? ESCAPE '\\'"
			args = append(args, likePattern(f.value))
		}
	}
	if q.Unread {
		sql += " AND json_extract(summary,'$.Seen')=0"
	}
	if q.HasAttachment {
		sql += " AND has_attachments=1"
	}
	if q.After != nil {
		sql += " AND COALESCE(unixepoch(json_extract(summary,'$.Date')),0)>=?"
		args = append(args, *q.After)
	}
	if q.Before != nil {
		sql += " AND COALESCE(unixepoch(json_extract(summary,'$.Date')),0)<?"
		args = append(args, *q.Before)
	}
	return sql, args
}
