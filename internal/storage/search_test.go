package storage

import (
	"slices"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
)

func rawMail(t *testing.T, body string) []byte {
	t.Helper()
	raw, _, err := codec.BuildMessage(account.Identity{Email: "sender@example.org"}, mail.Draft{To: "b@example.org", Body: body})
	must(t, err)
	return raw
}

func searchUIDs(items []mail.Summary) []mail.LocalID {
	out := []mail.LocalID{}
	for _, s := range items {
		out = append(out, s.UID)
	}
	return out
}

func expectSearch(t *testing.T, c *Cache, a account.Account, folder, query string, want []mail.LocalID) SearchResult {
	t.Helper()
	got, err := c.Search(t.Context(), a, folder, query, SearchLimit)
	must(t, err)
	if ids := searchUIDs(got.Items); !slices.Equal(ids, want) || got.Total != len(want) || got.Truncated {
		t.Fatalf("query %q: items=%v total=%d truncated=%v, want %v", query, ids, got.Total, got.Truncated, want)
	}
	return got
}

func TestSearchRetentionAndScopeIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	a := account.Account{ID: "a", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user"}}
	s := mail.Summary{UID: 9, Validity: 11, Subject: "原始主题", From: "alice@example.org"}
	s2 := mail.Summary{UID: 10, Validity: 11, Subject: "归档邮件", From: "alice@example.org"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s2, s}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s, rawMail(t, "保留的正文词")))

	// Folder and account scope isolation.
	must(t, c.StorePage(ctx, a, "Archive", Page{Items: []mail.Summary{{UID: 9, Validity: 11, Subject: "归档副本"}}}, true))
	if got := expectSearch(t, c, a, "Archive", "保留的正文词", nil); got.Cached != 1 {
		t.Fatalf("archive search: %+v", got)
	}
	for name, other := range map[string]account.Account{
		"login":   func() account.Account { v := a; v.Incoming.Username = "else"; return v }(),
		"host":    func() account.Account { v := a; v.Incoming.Host = "imap.other.example"; return v }(),
		"port":    func() account.Account { v := a; v.Incoming.Port = "1993"; return v }(),
		"account": func() account.Account { v := a; v.ID = "b"; return v }(),
	} {
		got, err := c.Search(ctx, other, "INBOX", "保留的正文词", 10)
		must(t, err)
		if len(got.Items) != 0 || got.Cached != 0 || got.Total != 0 {
			t.Fatalf("%s isolation leaked: %+v", name, got)
		}
	}

	// Summary refreshes and flag updates keep body search text.
	updated := s
	updated.Subject = "更新后的主题"
	updated.Seen = true
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s2, updated}}, true))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})
	expectSearch(t, c, a, "INBOX", "更新后的主题", []mail.LocalID{9})
	expectSearch(t, c, a, "INBOX", "原始主题", nil)

	updated.Seen = false
	must(t, c.Update(ctx, a, "INBOX", updated, false))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})

	must(t, c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 11, Existing: map[mail.LocalID]bool{9: true}}))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})
	added := mail.Summary{UID: 12, Validity: 11, Subject: "新摘要"}
	must(t, c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 11, Added: []mail.Summary{added}}))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})
	expectSearch(t, c, a, "INBOX", "新摘要", []mail.LocalID{12})

	_, err := c.EnqueueOperation(ctx, a, "INBOX", updated, ActionSeen, "true")
	must(t, err)
	must(t, c.ReapplyQueue(ctx, a))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})

	// Evicting the compressed body keeps the preview and searchable text and
	// does not count the search columns against the body quota.
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	found := false
	for _, item := range page.Items {
		if item.UID == 9 {
			found = true
			if item.Cached || item.Preview != "保留的正文词" || !item.Seen {
				t.Fatalf("evicted summary: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("evicted message left the loaded page")
	}
	evicted := expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})
	if evicted.Items[0].Cached || evicted.Items[0].Preview != "保留的正文词" {
		t.Fatalf("evicted search hit: %+v", evicted.Items[0])
	}
	var objects int
	must(t, c.db.QueryRow("SELECT COUNT(*) FROM objects").Scan(&objects))
	if objects != 0 {
		t.Fatalf("objects left after eviction: %d", objects)
	}

	// Search text persists across a restart.
	must(t, c.Close())
	c = openTest(t, dir)
	expectSearch(t, c, a, "INBOX", "保留的正文词", []mail.LocalID{9})

	// A new UIDVALIDITY replaces the old summaries and their body text.
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{{UID: 9, Validity: 12, Subject: "新版本"}}}, true))
	expectSearch(t, c, a, "INBOX", "保留的正文词", nil)
	expectSearch(t, c, a, "INBOX", "更新后的主题", nil)
	expectSearch(t, c, a, "INBOX", "新版本", []mail.LocalID{9})
	must(t, c.PutBody(ctx, a, "INBOX", mail.Summary{UID: 9, Validity: 12, Subject: "新版本"}, rawMail(t, "新版本正文")))
	expectSearch(t, c, a, "INBOX", "新版本正文", []mail.LocalID{9})
	expectSearch(t, c, a, "INBOX", "保留的正文词", nil)

	must(t, c.StorePage(ctx, a, "INBOX", Page{}, true))
	if got, err := c.Search(ctx, a, "INBOX", "新版本正文", SearchLimit); err != nil || len(got.Items) != 0 || got.Cached != 0 || got.Total != 0 {
		t.Fatalf("cleared folder still searchable: %+v %v", got, err)
	}
}

func TestSearchFolderConditionsPrecedeLimit(t *testing.T) {
	c := openTest(t, t.TempDir())
	ac := account.Account{ID: "work"}
	items := []mail.Summary{
		{Validity: 1, UID: 3, Subject: "周会", From: "Ada", Seen: true},
		{Validity: 1, UID: 2, Subject: "周会", From: "Ada"},
		{Validity: 1, UID: 1, Subject: "周会", From: "Ada"},
	}
	must(t, c.StorePage(t.Context(), ac, "INBOX", Page{Items: items}, true))
	got, err := c.SearchFolder(t.Context(), ac, "INBOX", LocalQuery{Unread: true, From: "ada", Subject: "周", Limit: 1})
	must(t, err)
	if got.Total != 2 || got.Cached != 3 || len(got.Items) != 1 || got.Items[0].UID != 2 || !got.Truncated {
		t.Fatal(got)
	}
}

func TestSearchBodySnippetIsLocalToResult(t *testing.T) {
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a"}
	s := mail.Summary{UID: 1, Validity: 1, Subject: "项目"}
	ctx := t.Context()
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s, rawMail(t, strings.Repeat("前言", 200)+"预算变更"+strings.Repeat("后记", 200))))
	r := expectSearch(t, c, a, "INBOX", "预算", []mail.LocalID{1})
	if snippet := r.Snippets[1]; !strings.Contains(snippet, "预算变更") || len([]rune(snippet)) > 100 || strings.Contains(r.Items[0].Preview, "预算") {
		t.Fatal(snippet, r.Items[0].Preview)
	}
}
