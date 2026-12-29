package cache_test

import (
	"slices"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mailcache"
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

func expectSearch(t *testing.T, c *mailcache.Cache, a account.Account, folder, query string, want []mail.LocalID) mailcache.SearchResult {
	t.Helper()
	got, err := c.Search(t.Context(), a, folder, query, mailcache.SearchLimit)
	must(t, err)
	if ids := searchUIDs(got.Items); !slices.Equal(ids, want) || got.Total != len(want) || got.Truncated {
		t.Fatalf("query %q: items=%v total=%d truncated=%v, want %v", query, ids, got.Total, got.Truncated, want)
	}
	return got
}

func TestSearchSummaryBodyUnicodeAndWildcards(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user"}}
	base := func(uid uint32, subject string) mail.Summary {
		return mail.Summary{UID: mail.LocalID(uid), Validity: 7, Subject: subject}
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
	must(t, c.StorePage(ctx, a, "INBOX", mailcache.Page{Items: []mail.Summary{s6, s5, s4, s3, s2, s1}}, true))
	must(t, c.PutBody(ctx, a, "INBOX", s1, rawMail(t, "第一封正文的独特词")))
	must(t, c.PutBody(ctx, a, "INBOX", s2, rawMail(t, "正文里的雪豹 Needle 标记")))
	must(t, c.PutBody(ctx, a, "INBOX", s4, rawMail(t, "其他正文")))
	must(t, c.PutBody(ctx, a, "INBOX", s6, htmlRaw))

	for _, tc := range []struct {
		query string
		want  []mail.LocalID
	}{
		{"季度", []mail.LocalID{1}},
		{"ALICE@EXAMPLE.ORG", []mail.LocalID{1}},
		{"bob@example", []mail.LocalID{1}},
		{"CAROL", []mail.LocalID{1}},
		{"雪豹", []mail.LocalID{2}},
		{"needle", []mail.LocalID{2}},
		{"第一封正文", []mail.LocalID{1}},
		{"über", []mail.LocalID{4}},
		{"ÄPFEL", []mail.LocalID{4}},
		{"ÉLODIE", []mail.LocalID{4}},
		{"网页正文", []mail.LocalID{6}},
		{"uniquehtmlword", []mail.LocalID{6}},
		{"隐藏脚本词", []mail.LocalID{}},
		{"100%", []mail.LocalID{2}},
		{"%", []mail.LocalID{2}},
		{"_", []mail.LocalID{2}},
		{`\`, []mail.LocalID{2}},
		{"未缓存正文", []mail.LocalID{3}},
		{"未缓存正文词", []mail.LocalID{}},
		{"不存在于缓存", []mail.LocalID{}},
		{"  季度   计划  ", []mail.LocalID{}},
		{"  季度 计划  ", []mail.LocalID{}},
		{"  季度计划  ", []mail.LocalID{1}},
		{"\x1f", []mail.LocalID{}},
	} {
		got := expectSearch(t, c, a, "INBOX", tc.query, tc.want)
		if got.Cached != 6 {
			t.Fatalf("query %q cached count %d, want 6", tc.query, got.Cached)
		}
	}
	if mailcache.NormalizeSearch("  Hello\tWORLD\n ") != "hello world" {
		t.Fatalf("normalization: %q", mailcache.NormalizeSearch("  Hello\tWORLD\n "))
	}
}

func TestSearchAcrossOldPagesOrderLimitAndBody(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a"}
	all := []mail.Summary{}
	for uid := 105; uid >= 1; uid-- {
		subject := "枢纽 共同词"
		if uid > 5 {
			subject = "普通邮件 枢纽"
		}
		all = append(all, mail.Summary{UID: mail.LocalID(uid), Validity: 3, Subject: subject})
	}
	must(t, c.StorePage(ctx, a, "INBOX", mailcache.Page{Items: all[:100], More: true}, true))
	must(t, c.StorePage(ctx, a, "INBOX", mailcache.Page{Items: all[100:], More: false}, false))

	page, err := c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 100 || page.Items[0].UID != 105 || page.Items[99].UID != 6 || !page.More {
		t.Fatalf("top page: %d items, first %v last %v more %v", len(page.Items), page.Items[0].UID, page.Items[len(page.Items)-1].UID, page.More)
	}
	// UIDs 1-5 are cached but outside the loaded top page.
	if got := expectSearch(t, c, a, "INBOX", "共同词", []mail.LocalID{5, 4, 3, 2, 1}); got.Cached != 105 || got.Truncated {
		t.Fatalf("old page search: %+v", got)
	}

	limited, err := c.Search(ctx, a, "INBOX", "枢纽", 3)
	must(t, err)
	if ids := searchUIDs(limited.Items); !slices.Equal(ids, []mail.LocalID{105, 104, 103}) || limited.Total != 105 || limited.Cached != 105 || !limited.Truncated {
		t.Fatalf("limited search: %v total=%d truncated=%v", ids, limited.Total, limited.Truncated)
	}
	full, err := c.Search(ctx, a, "INBOX", "枢纽", mailcache.SearchLimit)
	must(t, err)
	if len(full.Items) != 105 || full.Items[0].UID != 105 || full.Items[104].UID != 1 || full.Total != 105 || full.Truncated {
		t.Fatalf("full search: %d items, total %d, truncated %v", len(full.Items), full.Total, full.Truncated)
	}
	if mailcache.SearchLimit != 200 {
		t.Fatalf("search limit %d, want 200", mailcache.SearchLimit)
	}
	if _, err = c.Search(ctx, a, "INBOX", "枢纽", 0); err == nil {
		t.Fatal("zero search limit accepted")
	}

	old := all[104]
	must(t, c.PutBody(ctx, a, "INBOX", old, rawMail(t, "古老页面的正文标记")))
	if got := expectSearch(t, c, a, "INBOX", "古老页面", []mail.LocalID{1}); got.Cached != 105 || !got.Items[0].Cached {
		t.Fatalf("old page body search: %+v", got)
	}
	if got := expectSearch(t, c, a, "INBOX", "   ", nil); got.Cached != 105 {
		t.Fatalf("empty query: %+v", got)
	}
	if got, err := c.Search(ctx, a, "Archive", "枢纽", 10); err != nil || len(got.Items) != 0 || got.Cached != 0 || got.Total != 0 {
		t.Fatalf("other folder search: %+v %v", got, err)
	}
}
