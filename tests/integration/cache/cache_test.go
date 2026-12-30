package cache_test

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func openTest(t *testing.T, dir string) *storage.Cache {
	t.Helper()
	c, err := storage.Open(dir, testutil.Keys)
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

func TestReopenAndIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := account.Account{ID: "a", Incoming: account.Endpoint{Host: "imap.example.org", Username: "user"}}
	c := openTest(t, dir)
	s := mail.Summary{UID: 9, Validity: 11, Subject: "季度计划"}
	p := storage.Page{Folders: []mail.Folder{{Name: "INBOX"}, {Name: "测试"}}, Items: []mail.Summary{s}}
	raw, _, err := codec.BuildMessage(account.Identity{Email: "a@example.org"}, mail.Draft{To: "b@example.org", Body: "正文", Attachments: []mail.Attachment{{Name: "文档.txt", Data: []byte("data")}}})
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
	m, err := codec.DecodeMessage(s, got)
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
	a := account.Account{ID: "a"}
	first := storage.Page{Items: []mail.Summary{{UID: 4, Validity: 1}, {UID: 3, Validity: 1}}, More: true}
	last := storage.Page{Items: []mail.Summary{{UID: 2, Validity: 1}, {UID: 1, Validity: 1}}}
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
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{}, true))
	page, err = c.Load(ctx, a, "INBOX", 0, 100)
	must(t, err)
	if len(page.Items) != 0 {
		t.Fatal("empty mailbox not reconciled")
	}
}
func TestCachedPreviewAndAttachmentFlag(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a"}
	s := mail.Summary{UID: 7, Validity: 3, Subject: "项目"}
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Items: []mail.Summary{s}}, true))
	raw, _, err := codec.BuildMessage(account.Identity{Email: "a@example.org"}, mail.Draft{To: "b@example.org", Body: "第一行\n\n第二行", Attachments: []mail.Attachment{{Name: "报告.txt", Data: []byte("data")}}})
	must(t, err)
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].Preview != "第一行 第二行" || !page.Items[0].HasAttachments || !page.Items[0].Cached {
		t.Fatalf("preview metadata missing: %+v", page.Items)
	}
	// Refreshing summaries or flags keeps the cached preview and marker.
	s.Seen = true
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Items: []mail.Summary{s}}, true))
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
	a := account.Account{ID: "a"}
	s1 := mail.Summary{UID: 10, Validity: 4, Subject: "ten"}
	s2 := mail.Summary{UID: 11, Validity: 4, Subject: "eleven"}
	s3 := mail.Summary{UID: 12, Validity: 4, Subject: "twelve"}
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Folders: []mail.Folder{{Name: "INBOX"}}, Items: []mail.Summary{s3, s2, s1}, More: true}, true))
	raw, _, err := codec.BuildMessage(account.Identity{Email: "a@example.org"}, mail.Draft{To: "b@example.org", Body: "保留的正文\n\n第二段"})
	must(t, err)
	must(t, c.PutBody(ctx, a, "INBOX", s2, raw))

	state, ok, err := c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || !slices.Equal(state.UIDs, []mail.LocalID{10, 11, 12}) {
		t.Fatalf("wrong cached state: %+v %v", state, ok)
	}
	if _, ok, err = c.State(ctx, a, "Archive"); err != nil || ok {
		t.Fatal("unknown folder reported cached state", ok, err)
	}

	s4 := mail.Summary{UID: 13, Validity: 4, Subject: "thirteen"}
	changes := protocol.SyncChanges{
		Validity: 4,
		Added:    []mail.Summary{s4},
		Existing: map[mail.LocalID]bool{11: true, 12: false},
		Removed:  []mail.LocalID{10},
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
	must(t, c.SaveFolders(ctx, a, []mail.Folder{{Name: "INBOX"}, {Name: "Archive"}}))
	folders, err := c.Folders(ctx, a)
	must(t, err)
	if len(folders) != 2 {
		t.Fatal(folders)
	}
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || !slices.Equal(state.UIDs, []mail.LocalID{11, 12, 13}) {
		t.Fatalf("state after sync: %+v", state)
	}
	if err = c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 4, Full: true}); err == nil {
		t.Fatal("full resync applied incrementally")
	}
	if err = c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 4, Added: []mail.Summary{{UID: 14, Validity: 5}}}); err == nil {
		t.Fatal("stale validity accepted")
	}
}

func TestSyncBaselinePersistenceAndEmptyMailbox(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a"}
	s1 := mail.Summary{UID: 10, Validity: 4, Subject: "ten"}
	s2 := mail.Summary{UID: 11, Validity: 4, Subject: "eleven"}
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{
		Items: []mail.Summary{s2, s1}, More: true,
		Validity: 4, UIDNext: 12, HighestModSeq: 50,
	}, true))
	state, ok, err := c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || state.UIDNext != 12 || state.HighestModSeq != 50 ||
		!slices.Equal(state.UIDs, []mail.LocalID{10, 11}) {
		t.Fatalf("initial sync baseline: %+v ok=%v", state, ok)
	}
	// A failed merge must leave both messages and the modseq/UIDNEXT baseline
	// untouched. The caller can retry from the last complete pass.
	if err = c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{
		Validity: 99, UIDNext: 30, HighestModSeq: 999,
		Added: []mail.Summary{{UID: 12, Validity: 99}},
	}); err == nil {
		t.Fatal("stale UIDVALIDITY accepted")
	}
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.Validity != 4 || state.UIDNext != 12 || state.HighestModSeq != 50 ||
		!slices.Equal(state.UIDs, []mail.LocalID{10, 11}) {
		t.Fatalf("baseline changed after failed merge: %+v", state)
	}
	must(t, c.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{
		Validity: 4, UIDNext: 13, HighestModSeq: 55,
		Added:    []mail.Summary{{UID: 12, Validity: 4, Subject: "twelve"}},
		Existing: map[mail.LocalID]bool{11: true},
		Removed:  []mail.LocalID{10},
	}))
	state, ok, err = c.State(ctx, a, "INBOX")
	must(t, err)
	if !ok || state.UIDNext != 13 || state.HighestModSeq != 55 ||
		!slices.Equal(state.UIDs, []mail.LocalID{11, 12}) {
		t.Fatalf("baseline after successful merge: %+v", state)
	}

	// An empty mailbox with a recorded UIDVALIDITY is still incremental state.
	empty := account.Account{ID: "empty"}
	must(t, c.StorePage(ctx, empty, "INBOX", storage.Page{Validity: 9, UIDNext: 1, HighestModSeq: 7}, true))
	state, ok, err = c.State(ctx, empty, "INBOX")
	must(t, err)
	if !ok || state.Validity != 9 || state.UIDNext != 1 || state.HighestModSeq != 7 || len(state.UIDs) != 0 {
		t.Fatalf("empty mailbox state: %+v ok=%v", state, ok)
	}
	must(t, c.ApplySync(ctx, empty, "INBOX", protocol.SyncChanges{
		Validity: 9, UIDNext: 2, HighestModSeq: 8,
		Added: []mail.Summary{{UID: 1, Validity: 9, Subject: "first"}},
	}))
	page, err := c.Load(ctx, empty, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].Subject != "first" {
		t.Fatalf("empty mailbox did not accept first UID: %+v", page)
	}
}

func TestAccountSentReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	a := account.Account{ID: "a", Email: "user@example.org", Outgoing: account.Endpoint{Host: "smtp.example.org"}}
	c := openTest(t, dir)
	id, err := c.QueueSent(ctx, a, a.DefaultSender(), []byte("pending"))
	must(t, err)
	must(t, c.Close())
	c = openTest(t, dir)
	jobs, err := c.PendingSent(ctx, mc.Config{Accounts: []account.Account{a}})
	must(t, err)
	if len(jobs) != 1 || jobs[0].ID != id || jobs[0].Identity != a.DefaultSender() {
		t.Fatal("account sender not restored")
	}
}
