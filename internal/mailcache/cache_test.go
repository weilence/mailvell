package mailcache

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func openTest(t *testing.T, dir string) *Cache {
	t.Helper()
	c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenCurrentIsolatesUnsupportedSchema(t *testing.T) {
	dir := t.TempDir()
	original := openTest(t, dir)
	_, err := original.db.Exec("PRAGMA user_version=7")
	must(t, err)
	must(t, original.Close())

	a := mc.Account{ID: "test"}
	c, err := OpenCurrent(dir)
	must(t, err)
	must(t, c.StorePage(t.Context(), a, "INBOX", Page{Folders: []mc.Folder{{Name: "Archive"}}}, true))
	must(t, c.Close())
	if _, err := Open(dir); !errors.Is(err, errSchema) {
		t.Fatalf("original schema replaced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache-v6", "mail.db")); err != nil {
		t.Fatalf("isolated cache-v6 database missing: %v", err)
	}
	c, err = OpenCurrent(dir)
	must(t, err)
	defer c.Close()
	folders, err := c.Folders(t.Context(), a)
	must(t, err)
	if len(folders) != 1 || folders[0].Name != "Archive" {
		t.Fatal(folders)
	}
}

func TestReopenAndIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := mc.Account{ID: "a", Incoming: mc.Endpoint{Host: "imap.example.org", Username: "user"}}
	c := openTest(t, dir)
	s := mc.Summary{UID: 9, Validity: 11, Subject: "季度计划"}
	p := Page{Folders: []mc.Folder{{Name: "INBOX"}, {Name: "测试"}}, Items: []mc.Summary{s}}
	raw, _, err := mc.BuildMessage(mc.Identity{Email: "a@example.org"}, mc.Draft{To: "b@example.org", Body: "正文", Attachments: []mc.Attachment{{Name: "文档.txt", Data: []byte("data")}}})
	must(t, err)
	must(t, c.StorePage(ctx, a, "INBOX", p, true))
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	s.Seen = true
	must(t, c.Update(ctx, a, "INBOX", s, false))
	must(t, c.Close())
	c = openTest(t, dir)
	saved, err := c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(saved.Items) != 1 || !saved.Items[0].Cached || !saved.Items[0].Seen || saved.Items[0].Subject != s.Subject || len(saved.Folders) != 2 {
		t.Fatalf("wrong page %+v", saved)
	}
	got, err := c.Body(ctx, a, "INBOX", s)
	must(t, err)
	if !bytes.Equal(got, raw) {
		t.Fatal("changed raw message")
	}
	m, err := mc.DecodeMessage(s, got)
	must(t, err)
	if m.Body != "正文" || len(m.Attachments) != 1 || string(m.Attachments[0].Data) != "data" {
		t.Fatal("MIME round trip")
	}
	other := a
	other.Incoming.Username = "else"
	if _, err = c.Body(ctx, other, "INBOX", s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("login isolation")
	}
	other = a
	other.ID = "b"
	if _, err = c.Body(ctx, other, "INBOX", s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("account isolation")
	}
	if _, err = c.Body(ctx, a, "测试", s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("folder isolation")
	}
	must(t, c.StorePage(ctx, other, "INBOX", p, true))
	must(t, c.PutBody(ctx, other, "INBOX", s, raw))
	files, err := filepath.Glob(filepath.Join(dir, "messages", "*", "*", "*.eml.zst"))
	must(t, err)
	if len(files) != 1 {
		t.Fatal("deduplication", files)
	}
	p.Items[0].Validity++
	must(t, c.StorePage(ctx, a, "INBOX", p, true))
	if _, err = c.Body(ctx, a, "INBOX", s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale UID")
	}
	if _, err = c.Body(ctx, a, "INBOX", p.Items[0]); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("recycled UID inherited body")
	}
	if _, err = c.Body(ctx, other, "INBOX", s); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(files[0], []byte("broken"), 0600))
	if _, err = c.Body(ctx, other, "INBOX", s); err == nil {
		t.Fatal("accepted corrupt message")
	}
	must(t, c.PutBody(ctx, other, "INBOX", s, raw))
	_, err = c.Body(ctx, other, "INBOX", s)
	must(t, err)
}

func TestPaginationAndQuota(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a"}
	first := Page{Items: []mc.Summary{{UID: 4, Validity: 1}, {UID: 3, Validity: 1}}, More: true}
	last := Page{Items: []mc.Summary{{UID: 2, Validity: 1}, {UID: 1, Validity: 1}}}
	must(t, c.StorePage(ctx, a, "INBOX", first, true))
	must(t, c.StorePage(ctx, a, "INBOX", last, false))
	must(t, c.StorePage(ctx, a, "INBOX", first, true))
	page, err := c.Load(ctx, a, "INBOX", 2, 2)
	must(t, err)
	if len(page.Items) != 2 || page.Items[0].UID != 2 {
		t.Fatal(page)
	}
	must(t, c.PutBody(ctx, a, "INBOX", last.Items[0], []byte("a")))
	must(t, c.PutBody(ctx, a, "INBOX", last.Items[1], []byte("b")))
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	page, err = c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 4 || page.Items[2].Cached || page.Items[3].Cached {
		t.Fatal("quota must only evict bodies")
	}
	must(t, c.Update(ctx, a, "INBOX", first.Items[0], true))
	page, err = c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 3 {
		t.Fatal(page)
	}
	must(t, c.StorePage(ctx, a, "INBOX", Page{}, true))
	page, err = c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 0 {
		t.Fatal("empty mailbox not reconciled")
	}
}
func TestCachedPreviewAndAttachmentFlag(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a"}
	s := mc.Summary{UID: 7, Validity: 3, Subject: "项目"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{s}}, true))
	raw, _, err := mc.BuildMessage(mc.Identity{Email: "a@example.org"}, mc.Draft{To: "b@example.org", Body: "第一行\n\n第二行", Attachments: []mc.Attachment{{Name: "报告.txt", Data: []byte("data")}}})
	must(t, err)
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].Preview != "第一行 第二行" || !page.Items[0].HasAttachments || !page.Items[0].Cached {
		t.Fatalf("preview metadata missing: %+v", page.Items)
	}
	// Refreshing summaries or flags keeps the cached preview and marker.
	s.Seen = true
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: []mc.Summary{s}}, true))
	must(t, c.Update(ctx, a, "INBOX", s, false))
	page, err = c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if page.Items[0].Preview != "第一行 第二行" || !page.Items[0].HasAttachments || !page.Items[0].Seen {
		t.Fatalf("summary refresh dropped metadata: %+v", page.Items[0])
	}
	// Evicting the body clears Cached but keeps the cached preview metadata.
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	page, err = c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if page.Items[0].Cached || page.Items[0].Preview != "第一行 第二行" || !page.Items[0].HasAttachments {
		t.Fatalf("eviction result: %+v", page.Items[0])
	}
}

func TestIncrementalCacheSync(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a"}
	s1 := mc.Summary{UID: 10, Validity: 4, Subject: "ten"}
	s2 := mc.Summary{UID: 11, Validity: 4, Subject: "eleven"}
	s3 := mc.Summary{UID: 12, Validity: 4, Subject: "twelve"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Folders: []mc.Folder{{Name: "INBOX"}}, Items: []mc.Summary{s3, s2, s1}, More: true}, true))
	raw, _, err := mc.BuildMessage(mc.Identity{Email: "a@example.org"}, mc.Draft{To: "b@example.org", Body: "保留的正文\n\n第二段"})
	must(t, err)
	must(t, c.PutBody(ctx, a, "INBOX", s2, raw))

	state, ok, err := c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || !slices.Equal(state.UIDs, []imap.UID{10, 11, 12}) {
		t.Fatalf("wrong cached state: %+v %v", state, ok)
	}
	if _, ok, err = c.State(ctx, a, "Archive"); err != nil || ok {
		t.Fatal("unknown folder reported cached state", ok, err)
	}

	s4 := mc.Summary{UID: 13, Validity: 4, Subject: "thirteen"}
	changes := mc.SyncChanges{
		Validity: 4,
		Added:    []mc.Summary{s4},
		Existing: map[imap.UID]bool{11: true, 12: false},
		Removed:  []imap.UID{10},
		More:     false,
	}
	must(t, c.ApplySync(ctx, a, "INBOX", changes))
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if page.More || len(page.Items) != 3 || page.Items[0].UID != 13 || page.Items[1].UID != 12 || page.Items[2].UID != 11 {
		t.Fatalf("applied page: %+v", page)
	}
	if seen := page.Items[2]; !seen.Seen || !seen.Cached || seen.Preview != "保留的正文 第二段" {
		t.Fatalf("flag update dropped metadata: %+v", seen)
	}
	if seen := page.Items[1]; seen.Seen {
		t.Fatalf("unchanged flag overwritten: %+v", seen)
	}
	if page.Items[0].Seen {
		t.Fatalf("new message reported seen: %+v", page.Items[0])
	}

	// Saving folders must not disturb cached pages, and State reflects the
	// applied delta.
	must(t, c.SaveFolders(ctx, a, []mc.Folder{{Name: "INBOX"}, {Name: "Archive"}}))
	folders, err := c.Folders(ctx, a)
	must(t, err)
	if len(folders) != 2 {
		t.Fatal(folders)
	}
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || !slices.Equal(state.UIDs, []imap.UID{11, 12, 13}) {
		t.Fatalf("state after sync: %+v", state)
	}
	if err = c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{Validity: 4, Full: true}); err == nil {
		t.Fatal("full resync applied incrementally")
	}
	if err = c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{Validity: 4, Added: []mc.Summary{{UID: 14, Validity: 5}}}); err == nil {
		t.Fatal("stale validity accepted")
	}
}

func TestSyncBaselinePersistenceAndEmptyMailbox(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := mc.Account{ID: "a"}
	s1 := mc.Summary{UID: 10, Validity: 4, Subject: "ten"}
	s2 := mc.Summary{UID: 11, Validity: 4, Subject: "eleven"}
	must(t, c.StorePage(ctx, a, "INBOX", Page{
		Items: []mc.Summary{s2, s1}, More: true,
		Validity: 4, UIDNext: 12, HighestModSeq: 50,
	}, true))
	state, ok, err := c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || state.UIDNext != 12 || state.HighestModSeq != 50 ||
		!slices.Equal(state.UIDs, []imap.UID{10, 11}) {
		t.Fatalf("initial sync baseline: %+v ok=%v", state, ok)
	}
	// A failed merge must leave both messages and the modseq/UIDNEXT baseline
	// untouched. The caller can retry from the last complete pass.
	if err = c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{
		Validity: 99, UIDNext: 30, HighestModSeq: 999,
		Added: []mc.Summary{{UID: 12, Validity: 99}},
	}); err == nil {
		t.Fatal("stale UIDVALIDITY accepted")
	}
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || state.UIDNext != 12 || state.HighestModSeq != 50 ||
		!slices.Equal(state.UIDs, []imap.UID{10, 11}) {
		t.Fatalf("baseline changed after failed merge: %+v", state)
	}
	must(t, c.ApplySync(ctx, a, "INBOX", mc.SyncChanges{
		Validity: 4, UIDNext: 13, HighestModSeq: 55,
		Added:    []mc.Summary{{UID: 12, Validity: 4, Subject: "twelve"}},
		Existing: map[imap.UID]bool{11: true},
		Removed:  []imap.UID{10},
	}))
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.UIDNext != 13 || state.HighestModSeq != 55 ||
		!slices.Equal(state.UIDs, []imap.UID{11, 12}) {
		t.Fatalf("baseline after successful merge: %+v", state)
	}

	// An empty mailbox with a recorded UIDVALIDITY is still incremental state.
	empty := mc.Account{ID: "empty"}
	must(t, c.StorePage(ctx, empty, "INBOX", Page{Validity: 9, UIDNext: 1, HighestModSeq: 7}, true))
	state, ok, err = c.State(ctx, empty, "INBOX")
	must(t, err)
	if !ok || state.Validity != 9 || state.UIDNext != 1 || state.HighestModSeq != 7 || len(state.UIDs) != 0 {
		t.Fatalf("empty mailbox state: %+v ok=%v", state, ok)
	}
	must(t, c.ApplySync(ctx, empty, "INBOX", mc.SyncChanges{
		Validity: 9, UIDNext: 2, HighestModSeq: 8,
		Added: []mc.Summary{{UID: 1, Validity: 9, Subject: "first"}},
	}))
	page, err := c.Load(ctx, empty, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].Subject != "first" {
		t.Fatalf("empty mailbox did not accept first UID: %+v", page)
	}
}

func TestOpenCurrentPreservesOldV5Cache(t *testing.T) {
	dir := t.TempDir()
	old := openTest(t, dir)
	_, err := old.db.Exec("PRAGMA user_version=5")
	must(t, err)
	must(t, old.Close())
	current, err := OpenCurrent(dir)
	must(t, err)
	defer current.Close()
	if _, err := os.Stat(filepath.Join(dir, "cache-v6", "mail.db")); err != nil {
		t.Fatalf("cache-v6 was not created: %v", err)
	}
	kept, err := Open(filepath.Join(dir, "cache-v6"))
	must(t, err)
	must(t, kept.Close())
	if _, err := os.Stat(filepath.Join(dir, "mail.db")); err != nil {
		t.Fatalf("old database disappeared: %v", err)
	}
}

func TestPendingSentReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := mc.Account{ID: "a", Email: "user@example.org"}
	i := mc.Identity{ID: "smtp", Email: "alias@example.org", AccountID: a.ID}
	cfg := mc.Config{Accounts: []mc.Account{a}, Identities: []mc.Identity{i}}
	c := openTest(t, dir)
	raw := []byte("Message-ID: <test@example.org>\r\n\r\nbody")
	id, err := c.QueueSent(ctx, a, i, raw)
	must(t, err)
	must(t, c.Close())
	c = openTest(t, dir)
	must(t, c.Trim(ctx))
	pending, err := c.PendingSent(ctx, cfg)
	must(t, err)
	if len(pending) != 1 || pending[0].ID != id {
		t.Fatal("missing persisted job")
	}
	other := a
	other.Incoming.Username = "another"
	if _, err = c.SentBytes(ctx, id, other, i); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrong target allowed")
	}
	got, err := c.SentBytes(ctx, id, a, i)
	must(t, err)
	if !bytes.Equal(got, raw) {
		t.Fatal("archive changed")
	}
	must(t, c.FinishSent(ctx, id))
	pending, err = c.PendingSent(ctx, cfg)
	must(t, err)
	if len(pending) != 0 {
		t.Fatal("completed archive remained queued")
	}
	_, err = c.db.Exec("PRAGMA user_version=100")
	must(t, err)
	must(t, c.Close())
	if newer, err := Open(dir); err == nil {
		newer.Close()
		t.Fatal("unsupported schema opened")
	}
}
func TestStaleWriteCleanup(t *testing.T) {
	c := openTest(t, t.TempDir())
	ctx := t.Context()
	a := mc.Account{ID: "a"}
	s := mc.Summary{Validity: 2, UID: 1}
	raw := []byte("orphan")
	if err := c.PutBody(ctx, a, "INBOX", s, raw); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	path, err := c.path(digest(raw))
	must(t, err)
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan after stale write")
	}
	if _, err = c.path("../../outside"); err == nil {
		t.Fatal("invalid path accepted")
	}
}
func TestAccountSentReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := mc.Account{ID: "a", Email: "user@example.org", Outgoing: mc.Endpoint{Host: "smtp.example.org"}}
	c := openTest(t, dir)
	id, err := c.QueueSent(ctx, a, a.DefaultSender(), []byte("pending"))
	must(t, err)
	must(t, c.Close())
	c = openTest(t, dir)
	jobs, err := c.PendingSent(ctx, mc.Config{Accounts: []mc.Account{a}})
	must(t, err)
	if len(jobs) != 1 || jobs[0].ID != id || jobs[0].Identity != a.DefaultSender() {
		t.Fatal("account sender not restored")
	}
}
