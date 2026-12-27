package mailcache

import (
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func rawMail(t *testing.T, body string) []byte {
	t.Helper()
	raw, _, err := mc.BuildMessage(mc.Identity{Email: "sender@example.org"}, mc.Draft{To: "b@example.org", Body: body})
	must(t, err)
	return raw
}

func searchUIDs(items []mc.Summary) []imap.UID {
	out := []imap.UID{}
	for _, s := range items {
		out = append(out, s.UID)
	}
	return out
}

func expectSearch(t *testing.T, c *Cache, a mc.Account, folder, query string, want []imap.UID) SearchResult {
	t.Helper()
	got, err := c.Search(t.Context(), a, folder, query, SearchLimit)
	must(t, err)
	if ids := searchUIDs(got.Items); !slices.Equal(ids, want) || got.Total != len(want) || got.Truncated {
		t.Fatalf("query %q: items=%v total=%d truncated=%v, want %v", query, ids, got.Total, got.Truncated, want)
	}
	return got
}

func TestSearchSummaryBodyUnicodeAndWildcards(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a", Incoming: mc.Endpoint{Host: "imap.example.org", Port: "993", Username: "user"}}
	base := func(uid uint32, subject string) mc.Summary {
		return mc.Summary{UID: imap.UID(uid), Validity: 7, Subject: subject}
	}
	s1 := base(1, "季度计划")
	s1.From = "Alice <alice@example.org>"
	s1.To = "Bob <bob@example.org>"
	s1.Cc = "Carol <carol@example.org>"
	s2 := base(2, `100%_完成\归档`)
	s3 := base(3, "未缓存正文")
	s4 := base(4, "Über Äpfel")
	s4.From = "Élodie <elodie@example.org>"
	s5 := base(5, "折扣 1000 元")
	s6 := base(6, "网页邮件")
	htmlRaw := []byte("From: sender@example.org\r\nTo: b@example.org\r\nSubject: 网页邮件\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\n\r\n<html><body><p>网页正文 <b>UniqueHtmlWord</b></p><script>隐藏脚本词</script></body></html>")
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{s6, s5, s4, s3, s2, s1}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s1, rawMail(t, "第一封正文的独特词")))
	must(t, c.PutBody(ctx, a, "INBOX", s2, rawMail(t, "正文里的雪豹 Needle 标记")))
	must(t, c.PutBody(ctx, a, "INBOX", s4, rawMail(t, "其他正文")))
	must(t, c.PutBody(ctx, a, "INBOX", s6, htmlRaw))

	for _, tc := range []struct {
		query string
		want  []imap.UID
	}{
		{"季度", []imap.UID{1}},
		{"ALICE@EXAMPLE.ORG", []imap.UID{1}},
		{"bob@example", []imap.UID{1}},
		{"CAROL", []imap.UID{1}},
		{"雪豹", []imap.UID{2}},
		{"needle", []imap.UID{2}},
		{"第一封正文", []imap.UID{1}},
		{"über", []imap.UID{4}},
		{"ÄPFEL", []imap.UID{4}},
		{"ÉLODIE", []imap.UID{4}},
		{"网页正文", []imap.UID{6}},
		{"uniquehtmlword", []imap.UID{6}},
		{"隐藏脚本词", []imap.UID{}},
		{"100%", []imap.UID{2}},
		{"%", []imap.UID{2}},
		{"_", []imap.UID{2}},
		{`\`, []imap.UID{2}},
		{"未缓存正文", []imap.UID{3}},
		{"未缓存正文词", []imap.UID{}},
		{"不存在于缓存", []imap.UID{}},
		{"  季度   计划  ", []imap.UID{}},
		{"  季度 计划  ", []imap.UID{}},
		{"  季度计划  ", []imap.UID{1}},
		{"\x1f", []imap.UID{}},
	} {
		got := expectSearch(t, c, a, "INBOX", tc.query, tc.want)
		if got.Cached != 6 {
			t.Fatalf("query %q cached count %d, want 6", tc.query, got.Cached)
		}
	}
	if NormalizeSearch("  Hello\tWORLD\n ") != "hello world" {
		t.Fatalf("normalization: %q", NormalizeSearch("  Hello\tWORLD\n "))
	}
}

func TestSearchAcrossOldPagesOrderLimitAndBody(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a"}
	all := []mc.Summary{}
	for uid := 105; uid >= 1; uid-- {
		subject := "枢纽 共同词"
		if uid > 5 {
			subject = "普通邮件 枢纽"
		}
		all = append(all, mc.Summary{UID: imap.UID(uid), Validity: 3, Subject: subject})
	}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: all[:100], More: true}, true))
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: all[100:], More: false}, false))

	page, err := c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 100 || page.Items[0].UID != 105 || page.Items[99].UID != 6 || !page.More {
		t.Fatalf("top page: %d items, first %v last %v more %v", len(page.Items), page.Items[0].UID, page.Items[len(page.Items)-1].UID, page.More)
	}
	// UIDs 1-5 are cached but outside the loaded top page.
	if got := expectSearch(t, c, a, "INBOX", "共同词", []imap.UID{5, 4, 3, 2, 1}); got.Cached != 105 || got.Truncated {
		t.Fatalf("old page search: %+v", got)
	}

	limited, err := c.Search(ctx, a, "INBOX", "枢纽", 3)
	must(t, err)
	if ids := searchUIDs(limited.Items); !slices.Equal(ids, []imap.UID{105, 104, 103}) || limited.Total != 105 || limited.Cached != 105 || !limited.Truncated {
		t.Fatalf("limited search: %v total=%d truncated=%v", ids, limited.Total, limited.Truncated)
	}
	full, err := c.Search(ctx, a, "INBOX", "枢纽", SearchLimit)
	must(t, err)
	if len(full.Items) != 105 || full.Items[0].UID != 105 || full.Items[104].UID != 1 || full.Total != 105 || full.Truncated {
		t.Fatalf("full search: %d items, total %d, truncated %v", len(full.Items), full.Total, full.Truncated)
	}
	if SearchLimit != 200 {
		t.Fatalf("search limit %d, want 200", SearchLimit)
	}
	if _, err = c.Search(ctx, a, "INBOX", "枢纽", 0); err == nil {
		t.Fatal("zero search limit accepted")
	}

	old := all[104]
	must(t, c.PutBody(ctx, a, "INBOX", old, rawMail(t, "古老页面的正文标记")))
	if got := expectSearch(t, c, a, "INBOX", "古老页面", []imap.UID{1}); got.Cached != 105 || !got.Items[0].Cached {
		t.Fatalf("old page body search: %+v", got)
	}
	if got := expectSearch(t, c, a, "INBOX", "   ", nil); got.Cached != 105 {
		t.Fatalf("empty query: %+v", got)
	}
	if got, err := c.Search(ctx, a, "Archive", "枢纽", 10); err != nil || len(got.Items) != 0 || got.Cached != 0 || got.Total != 0 {
		t.Fatalf("other folder search: %+v %v", got, err)
	}
}

func TestSearchRetentionAndScopeIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	a := mc.Account{ID: "a", Incoming: mc.Endpoint{Host: "imap.example.org", Port: "993", Username: "user"}}
	s := mc.Summary{UID: 9, Validity: 11, Subject: "原始主题", From: "alice@example.org"}
	s2 := mc.Summary{UID: 10, Validity: 11, Subject: "归档邮件", From: "alice@example.org"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{s2, s}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s, rawMail(t, "保留的正文词")))

	// Folder and account scope isolation.
	must(t, c.StorePage(ctx, a, "Archive", Page{Items: []mc.Summary{{UID: 9, Validity: 11, Subject: "归档副本"}}}, true))
	if got := expectSearch(t, c, a, "Archive", "保留的正文词", nil); got.Cached != 1 {
		t.Fatalf("archive search: %+v", got)
	}
	for name, other := range map[string]mc.Account{
		"login":   func() mc.Account { v := a; v.Incoming.Username = "else"; return v }(),
		"host":    func() mc.Account { v := a; v.Incoming.Host = "imap.other.example"; return v }(),
		"port":    func() mc.Account { v := a; v.Incoming.Port = "1993"; return v }(),
		"account": func() mc.Account { v := a; v.ID = "b"; return v }(),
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
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{s2, updated}}, true))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})
	expectSearch(t, c, a, "INBOX", "更新后的主题", []imap.UID{9})
	expectSearch(t, c, a, "INBOX", "原始主题", nil)

	updated.Seen = false
	must(t, c.Update(ctx, a, "INBOX", updated, false))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})

	must(t, c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{Validity: 11, Existing: map[imap.UID]bool{9: true}}))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})
	added := mc.Summary{UID: 12, Validity: 11, Subject: "新摘要"}
	must(t, c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{Validity: 11, Added: []mc.Summary{added}}))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})
	expectSearch(t, c, a, "INBOX", "新摘要", []imap.UID{12})

	_, err := c.EnqueueOperation(ctx, a, "INBOX", updated, ActionSeen, "true")
	must(t, err)
	must(t, c.ReapplyQueue(ctx, a))
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})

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
	evicted := expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})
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
	expectSearch(t, c, a, "INBOX", "保留的正文词", []imap.UID{9})

	// A new UIDVALIDITY replaces the old summaries and their body text.
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{{UID: 9, Validity: 12, Subject: "新版本"}}}, true))
	expectSearch(t, c, a, "INBOX", "保留的正文词", nil)
	expectSearch(t, c, a, "INBOX", "更新后的主题", nil)
	expectSearch(t, c, a, "INBOX", "新版本", []imap.UID{9})
	must(t, c.PutBody(ctx, a, "INBOX", mc.Summary{UID: 9, Validity: 12, Subject: "新版本"}, rawMail(t, "新版本正文")))
	expectSearch(t, c, a, "INBOX", "新版本正文", []imap.UID{9})
	expectSearch(t, c, a, "INBOX", "保留的正文词", nil)

	must(t, c.StorePage(ctx, a, "INBOX", Page{}, true))
	if got, err := c.Search(ctx, a, "INBOX", "新版本正文", SearchLimit); err != nil || len(got.Items) != 0 || got.Cached != 0 || got.Total != 0 {
		t.Fatalf("cleared folder still searchable: %+v %v", got, err)
	}
}
