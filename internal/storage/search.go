package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// SearchLimit caps the hits returned to the interface. Search still reports
// the complete match count so the interface can say that results are cut off.
const SearchLimit = 200

// SearchResult is one newest-first page of matches inside a cached folder.
// Cached is the number of cached messages in that folder, not the number of
// cached bodies.
type SearchResult struct {
	Items []mail.Summary
	// Snippets belong to this query only. Never replace the cached preview.
	Snippets  map[mail.LocalID]string
	Total     int
	Cached    int
	Truncated bool
}

// NormalizeSearch folds case and collapses whitespace for local substring
// matching. Stored searchable text and user queries use the same function so
// Chinese text and case changes compare consistently.
func NormalizeSearch(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// summarySearch combines normalized summary fields with a separator that a
// normalized query cannot contain, so a match never spans two fields.
func summarySearch(s mail.Summary) string {
	return NormalizeSearch(s.Subject) + "\n" + NormalizeSearch(s.From) + "\n" + NormalizeSearch(s.To) + "\n" + NormalizeSearch(s.Cc)
}

// likePattern escapes SQLite LIKE wildcards and the escape character itself.
func likePattern(query string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(query) + "%"
}

// Search reads only the local SQLite index. It matches subject, sender,
// recipients, copies and the text decoded when a body was cached. A query
// never touches the network or changes message flags.
func (c *Cache) Search(ctx context.Context, a account.Account, folder, query string, limit int) (SearchResult, error) {
	return c.SearchFolder(ctx, a, folder, LocalQuery{Text: query, Limit: limit})
}

// SearchFolder filters the complete cached folder before counting or limiting.
func (c *Cache) SearchFolder(ctx context.Context, a account.Account, folder string, query LocalQuery) (SearchResult, error) {
	if query.Limit <= 0 || query.Target != nil || query.Cursor != nil {
		return SearchResult{}, errors.New("invalid search limit")
	}
	key := Scope(a)
	var res SearchResult
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	// One read transaction keeps the total, cached count and page consistent
	// while sync and prefetch write other messages.
	defer tx.Rollback()
	shared, err := usesLabels(ctx, tx, a)
	if err != nil {
		return res, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM messages WHERE "+folderFilter(shared), key, folder).Scan(&res.Cached); err != nil {
		return res, err
	}
	scope := folderFilter(shared)
	where, args := appendLocalFilters(scope, []any{key, folder}, query)
	if where == scope {
		return res, nil
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM messages WHERE "+where, args...).Scan(&res.Total); err != nil {
		return res, err
	}
	if res.Total == 0 {
		return res, nil
	}
	// Limit the returned context in SQLite, even for a large cached body.
	snippet := "''"
	term := NormalizeSearch(query.Text)
	if term != "" {
		snippet = "CASE WHEN instr(body_search,?1)>0 THEN substr(body_search,max(1,instr(body_search,?1)-7),100) ELSE '' END"
		args = append([]any{term}, args...)
	}
	rows, err := tx.QueryContext(ctx, "SELECT summary,hash IS NOT NULL,preview,has_attachments,"+snippet+" FROM messages WHERE "+where+" ORDER BY "+mailboxOrder(shared)+" LIMIT ?", append(args, query.Limit)...)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var cached, hasAttachments bool
		var s mail.Summary
		var contextText string
		if err = rows.Scan(&data, &cached, &s.Preview, &hasAttachments, &contextText); err != nil {
			return res, err
		}
		if err = json.Unmarshal(data, &s); err != nil {
			return res, err
		}
		s.Cached = cached
		s.HasAttachments = hasAttachments
		if contextText != "" && !strings.Contains(NormalizeSearch(s.Preview), term) {
			if res.Snippets == nil {
				res.Snippets = make(map[mail.LocalID]string)
			}
			res.Snippets[s.UID] = contextText
		}
		res.Items = append(res.Items, s)
	}
	if err = rows.Err(); err != nil {
		return res, err
	}
	res.Truncated = res.Total > len(res.Items)
	return res, nil
}
