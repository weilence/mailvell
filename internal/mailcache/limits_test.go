package mailcache

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

func quotaAccount(id string) account.Account {
	return account.Account{ID: id, Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: id + "@example.org", Security: "TLS"}}
}

func objectSize(t *testing.T, c *Cache, raw []byte) int64 {
	t.Helper()
	var size int64
	if err := c.db.QueryRow("SELECT size FROM objects WHERE hash=?", digest(raw)).Scan(&size); err != nil {
		t.Fatal(err)
	}
	return size
}

func cachedFlags(t *testing.T, c *Cache, a account.Account, folder string) map[uint32]mail.Summary {
	t.Helper()
	page, err := c.Load(t.Context(), a, folder, 0, 100)
	must(t, err)
	out := map[uint32]mail.Summary{}
	for _, s := range page.Items {
		out[uint32(s.UID)] = s
	}
	return out
}

func objectCount(t *testing.T, c *Cache) int {
	t.Helper()
	var n int
	must(t, c.db.QueryRow("SELECT COUNT(*) FROM objects").Scan(&n))
	return n
}

func TestPerAccountLimitsEvictLeastRecentlyOpenedOnly(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a, b := quotaAccount("a"), quotaAccount("b")
	a1 := mail.Summary{UID: 1, Validity: 5, Subject: "甲旧邮件"}
	a2 := mail.Summary{UID: 2, Validity: 5, Subject: "甲新邮件"}
	b1 := mail.Summary{UID: 1, Validity: 5, Subject: "乙邮件"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{a2, a1}}, true))
	must(t, c.StorePage(ctx, b, "INBOX", Page{Items: []mail.Summary{b1}}, true))
	rawA1, _, err := codec.BuildMessage(account.Identity{Email: "sender@example.org"}, mail.Draft{
		To: "b@example.org", Subject: a1.Subject, Body: "甲的旧正文 UniqueOldBody",
		Attachments: []mail.Attachment{{Name: "附件.txt", Data: []byte("attachment")}},
	})
	must(t, err)
	rawA2 := rawMail(t, "甲的新正文")
	rawB := rawMail(t, "乙的正文")
	must(t, c.PutBody(ctx, a, "INBOX", a1, rawA1))
	must(t, c.PutBody(ctx, a, "INBOX", a2, rawA2))
	must(t, c.PutBody(ctx, b, "INBOX", b1, rawB))

	// Mark a1 as least recently opened, then read it: a2 becomes the LRU.
	_, err = c.db.Exec("UPDATE objects SET touched=? WHERE hash=?", int64(100), digest(rawA1))
	must(t, err)
	_, err = c.db.Exec("UPDATE objects SET touched=? WHERE hash=?", int64(200), digest(rawA2))
	must(t, err)
	if _, err = c.Body(ctx, a, "INBOX", a1); err != nil {
		t.Fatal(err)
	}

	sizeA1, sizeA2, sizeB := objectSize(t, c, rawA1), objectSize(t, c, rawA2), objectSize(t, c, rawB)
	usedA, err := c.Usage(ctx, a)
	must(t, err)
	usedB, err := c.Usage(ctx, b)
	must(t, err)
	if usedA != sizeA1+sizeA2 || usedB != sizeB {
		t.Fatalf("usage A=%d want %d, B=%d want %d", usedA, sizeA1+sizeA2, usedB, sizeB)
	}

	c.SetCacheLimit(a, usedA-1)
	must(t, c.Trim(ctx))
	flagsA := cachedFlags(t, c, a, "INBOX")
	if !flagsA[1].Cached || flagsA[2].Cached {
		t.Fatalf("wrong LRU eviction: %+v", flagsA)
	}
	if !flagsA[1].HasAttachments || flagsA[1].Preview == "" {
		t.Fatalf("retained body lost metadata: %+v", flagsA[1])
	}
	// The evicted message keeps its summary, preview, attachment marker and
	// searchable body text.
	if flagsA[2].Subject != a2.Subject || flagsA[2].Preview != "甲的新正文" || flagsA[2].HasAttachments {
		t.Fatalf("evicted message lost metadata: %+v", flagsA[2])
	}
	expectSearch(t, c, a, "INBOX", "甲的新正文", []mail.LocalID{2})
	expectSearch(t, c, a, "INBOX", "甲旧邮件", []mail.LocalID{1})
	usedA, err = c.Usage(ctx, a)
	must(t, err)
	if usedA != sizeA1 {
		t.Fatalf("usage A=%d want %d", usedA, sizeA1)
	}

	// Account B is within its own budget and is untouched.
	flagsB := cachedFlags(t, c, b, "INBOX")
	if !flagsB[1].Cached {
		t.Fatalf("other account's body evicted: %+v", flagsB[1])
	}
	gotB, err := c.Body(ctx, b, "INBOX", b1)
	must(t, err)
	if !bytes.Equal(gotB, rawB) {
		t.Fatal("other account's body changed")
	}
	usedB, err = c.Usage(ctx, b)
	must(t, err)
	if usedB != sizeB {
		t.Fatalf("usage B=%d want %d", usedB, sizeB)
	}
	pathA1, err := c.path(digest(rawA1))
	must(t, err)
	if _, err = os.Stat(pathA1); err != nil {
		t.Fatalf("retained file missing: %v", err)
	}
	pathA2, err := c.path(digest(rawA2))
	must(t, err)
	if _, err = os.Stat(pathA2); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("evicted file still exists: %v", err)
	}
}

func TestSharedBodyUsageAndReferenceRelease(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	a, b := quotaAccount("a"), quotaAccount("b")
	sa := mail.Summary{UID: 1, Validity: 3, Subject: "共享甲"}
	sb := mail.Summary{UID: 1, Validity: 3, Subject: "共享乙"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{sa}}, true))
	must(t, c.StorePage(ctx, b, "INBOX", Page{Items: []mail.Summary{sb}}, true))
	raw := rawMail(t, "共享正文 SharedNeedle")
	must(t, c.PutBody(ctx, a, "INBOX", sa, raw))
	must(t, c.PutBody(ctx, b, "INBOX", sb, raw))
	size := objectSize(t, c, raw)
	files, err := filepath.Glob(filepath.Join(dir, "messages", "*", "*", "*.eml.zst"))
	must(t, err)
	if len(files) != 1 || objectCount(t, c) != 1 {
		t.Fatalf("shared body not deduplicated: files=%v", files)
	}
	for name, ac := range map[string]account.Account{"A": a, "B": b} {
		used, err := c.Usage(ctx, ac)
		must(t, err)
		if used != size {
			t.Fatalf("usage %s=%d want %d", name, used, size)
		}
	}

	// Account A is over budget. Only A's reference is released; B keeps both
	// the shared object row and its file.
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	flagsA := cachedFlags(t, c, a, "INBOX")
	if flagsA[1].Cached || flagsA[1].Preview != "共享正文 SharedNeedle" {
		t.Fatalf("account A eviction wrong: %+v", flagsA[1])
	}
	expectSearch(t, c, a, "INBOX", "SharedNeedle", []mail.LocalID{1})
	usedA, err := c.Usage(ctx, a)
	must(t, err)
	if usedA != 0 {
		t.Fatalf("usage A=%d want 0", usedA)
	}
	flagsB := cachedFlags(t, c, b, "INBOX")
	if !flagsB[1].Cached {
		t.Fatalf("account B lost shared body: %+v", flagsB[1])
	}
	got, err := c.Body(ctx, b, "INBOX", sb)
	must(t, err)
	if !bytes.Equal(got, raw) {
		t.Fatal("shared body changed")
	}
	if objectCount(t, c) != 1 {
		t.Fatal("shared object deleted while still referenced")
	}
	if _, err = os.Stat(files[0]); err != nil {
		t.Fatalf("shared file deleted while still referenced: %v", err)
	}
	usedB, err := c.Usage(ctx, b)
	must(t, err)
	if usedB != size {
		t.Fatalf("usage B=%d want %d", usedB, size)
	}

	// Once the last account is over budget, the object row and file go away.
	c.SetCacheLimit(b, 1)
	must(t, c.Trim(ctx))
	flagsB = cachedFlags(t, c, b, "INBOX")
	if flagsB[1].Cached || flagsB[1].Preview != "共享正文 SharedNeedle" {
		t.Fatalf("account B eviction wrong: %+v", flagsB[1])
	}
	expectSearch(t, c, b, "INBOX", "SharedNeedle", []mail.LocalID{1})
	if objectCount(t, c) != 0 {
		t.Fatal("unreferenced object row remained")
	}
	if _, err = os.Stat(files[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unreferenced file remained: %v", err)
	}
	for name, ac := range map[string]account.Account{"A": a, "B": b} {
		used, err := c.Usage(ctx, ac)
		must(t, err)
		if used != 0 {
			t.Fatalf("usage %s=%d after eviction, want 0", name, used)
		}
	}
}

func TestUsageCountsDistinctObjectsOncePerAccount(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := quotaAccount("a")
	s1 := mail.Summary{UID: 1, Validity: 1, Subject: "同正文一"}
	s2 := mail.Summary{UID: 2, Validity: 1, Subject: "同正文二"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s2, s1}}, true))
	raw := rawMail(t, "同一份正文")
	must(t, c.PutBody(ctx, a, "INBOX", s1, raw))
	must(t, c.PutBody(ctx, a, "INBOX", s2, raw))
	size := objectSize(t, c, raw)
	used, err := c.Usage(ctx, a)
	must(t, err)
	if used != size {
		t.Fatalf("usage=%d want the shared object once (%d)", used, size)
	}
	// A budget equal to the object keeps both references.
	c.SetCacheLimit(a, size)
	must(t, c.Trim(ctx))
	if flags := cachedFlags(t, c, a, "INBOX"); !flags[1].Cached || !flags[2].Cached {
		t.Fatalf("bodies evicted within budget: %+v", flags)
	}
	// Evicting the single object releases every reference of this account.
	c.SetCacheLimit(a, size-1)
	must(t, c.Trim(ctx))
	if flags := cachedFlags(t, c, a, "INBOX"); flags[1].Cached || flags[2].Cached {
		t.Fatalf("shared references survived eviction: %+v", flags)
	}
	if used, err = c.Usage(ctx, a); err != nil || used != 0 {
		t.Fatalf("usage after eviction=%d err=%v", used, err)
	}
}

func TestCacheLimitFallbackAndTrimAfterChange(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := quotaAccount("a")
	s1 := mail.Summary{UID: 1, Validity: 2, Subject: "第一条"}
	s2 := mail.Summary{UID: 2, Validity: 2, Subject: "第二条"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s2, s1}}, true))
	raw1, raw2 := rawMail(t, "第一条正文"), rawMail(t, "第二条正文")
	must(t, c.PutBody(ctx, a, "INBOX", s1, raw1))
	must(t, c.PutBody(ctx, a, "INBOX", s2, raw2))
	size1, size2 := objectSize(t, c, raw1), objectSize(t, c, raw2)
	used, err := c.Usage(ctx, a)
	must(t, err)
	if used != size1+size2 {
		t.Fatalf("usage=%d want %d", used, size1+size2)
	}
	// Zero, negative and invalid limits fall back to the default 5 GiB.
	if account.DefaultCacheLimit != 5<<30 {
		t.Fatalf("default cache limit=%d", account.DefaultCacheLimit)
	}
	for _, limit := range []int64{0, -1, -(1 << 40)} {
		c.SetCacheLimit(a, limit)
		must(t, c.Trim(ctx))
		if got, err := c.Usage(ctx, a); err != nil || got != used {
			t.Fatalf("limit %d evicted bodies: usage=%d err=%v", limit, got, err)
		}
	}
	// Changing the limit takes effect on the next trim: keep only the newest.
	c.SetCacheLimit(a, size2)
	must(t, c.Trim(ctx))
	flags := cachedFlags(t, c, a, "INBOX")
	if flags[1].Cached || !flags[2].Cached {
		t.Fatalf("limit change did not evict the oldest: %+v", flags)
	}
	if got, err := c.Usage(ctx, a); err != nil || got != size2 {
		t.Fatalf("usage after change=%d err=%v, want %d", got, err, size2)
	}
	// A full replacement map with only another account keeps this account on
	// the default, so its remaining body survives.
	c.SetCacheLimits(map[string]int64{Scope(quotaAccount("other")): 1})
	must(t, c.Trim(ctx))
	if flags = cachedFlags(t, c, a, "INBOX"); !flags[2].Cached {
		t.Fatalf("default fallback evicted remaining body: %+v", flags)
	}
}

func TestTrimRemovesOrphanedObjectsAfterReferenceRemoval(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	a, b := quotaAccount("a"), quotaAccount("b")
	sa := mail.Summary{UID: 1, Validity: 4, Subject: "孤儿甲"}
	sb := mail.Summary{UID: 1, Validity: 4, Subject: "孤儿乙"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{sa}}, true))
	must(t, c.StorePage(ctx, b, "INBOX", Page{Items: []mail.Summary{sb}}, true))
	raw := rawMail(t, "孤儿正文 OrphanNeedle")
	must(t, c.PutBody(ctx, a, "INBOX", sa, raw))
	must(t, c.PutBody(ctx, b, "INBOX", sb, raw))
	path, err := c.path(digest(raw))
	must(t, err)

	// Resyncing A without the message removes its reference, not B's.
	must(t, c.StorePage(ctx, a, "INBOX", Page{}, true))
	must(t, c.Trim(ctx))
	if objectCount(t, c) != 1 {
		t.Fatal("object still referenced by B was removed")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("file still referenced by B was removed: %v", err)
	}
	// Removing B's last reference leaves an orphan object that trim deletes.
	must(t, c.Update(ctx, b, "INBOX", sb, true))
	must(t, c.Trim(ctx))
	if objectCount(t, c) != 0 {
		t.Fatal("orphan object remained")
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan file remained: %v", err)
	}
	expectSearch(t, c, b, "INBOX", "OrphanNeedle", nil)
	if _, err = c.Body(ctx, b, "INBOX", sb); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("removed message body still readable: %v", err)
	}
}

func TestPerAccountQuotaConcurrentReadsWritesAndTrim(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	accounts := []account.Account{quotaAccount("a"), quotaAccount("b")}
	type entry struct {
		s   mail.Summary
		raw []byte
	}
	fixtures := map[string][]entry{}
	for idx, ac := range accounts {
		var items []mail.Summary
		for i := 0; i < 4; i++ {
			s := mail.Summary{UID: mail.LocalID(i + 1), Validity: 6, Subject: fmt.Sprintf("%s-%d", ac.ID, i)}
			items = append([]mail.Summary{s}, items...)
			data := make([]byte, 8192)
			rng := rand.New(rand.NewSource(int64(idx*10 + i + 1)))
			if _, err := rng.Read(data); err != nil {
				t.Fatal(err)
			}
			raw := rawMail(t, base64.StdEncoding.EncodeToString(data))
			fixtures[ac.ID] = append(fixtures[ac.ID], entry{s: s, raw: raw})
		}
		must(t, c.StorePage(ctx, ac, "INBOX", Page{Items: items}, true))
	}
	var wg sync.WaitGroup
	errs := make(chan error, 128)
	record := func(err error) {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			select {
			case errs <- err:
			default:
			}
		}
	}
	for _, ac := range accounts {
		ac := ac
		wg.Add(2)
		// Background prefetch-style writes and flag/summary updates.
		go func() {
			defer wg.Done()
			for round := 0; round < 3; round++ {
				for _, e := range fixtures[ac.ID] {
					record(c.PutBody(ctx, ac, "INBOX", e.s, e.raw))
					record(c.Update(ctx, ac, "INBOX", e.s, false))
					if _, err := c.Usage(ctx, ac); err != nil {
						record(err)
					}
				}
			}
		}()
		// Interactive body reads can race with trimming.
		go func() {
			defer wg.Done()
			for round := 0; round < 20; round++ {
				for _, e := range fixtures[ac.ID] {
					if _, err := c.Body(ctx, ac, "INBOX", e.s); err != nil {
						record(err)
					}
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for round := 0; round < 10; round++ {
			record(c.Trim(ctx))
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	limits := []int64{9000, 10000}
	for i, ac := range accounts {
		c.SetCacheLimit(ac, limits[i])
	}
	must(t, c.Trim(ctx))
	for i, ac := range accounts {
		used, err := c.Usage(ctx, ac)
		must(t, err)
		if used > limits[i] {
			t.Fatalf("account %s usage %d exceeds its limit %d", ac.ID, used, limits[i])
		}
		page, err := c.Load(ctx, ac, "INBOX", 0, 10)
		must(t, err)
		for _, s := range page.Items {
			if !s.Cached {
				continue
			}
			if _, err := c.Body(ctx, ac, "INBOX", s); err != nil {
				t.Fatalf("cached message %s/%d unreadable after concurrent trim: %v", ac.ID, s.UID, err)
			}
		}
	}
}
