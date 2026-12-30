package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestDecodedWorkingSet(t *testing.T) {
	var l decodedLRU
	key := func(i int) decodedKey { return decodedKey{uid: uint32(i)} }
	for i := range decodedEntries {
		l.add(key(i), mail.Message{Body: "hello"})
	}
	l.get(key(0))
	l.add(key(decodedEntries), mail.Message{Body: "another"})
	if _, ok := l.get(key(1)); ok {
		t.Fatal("oldest entry was not evicted")
	}
	if _, ok := l.get(key(0)); !ok {
		t.Fatal("recently used entry was evicted")
	}
	large := strings.Repeat("x", maxDecodedEntry)
	if l.add(key(100), mail.Message{Body: large, HTML: "x"}) {
		t.Fatal("oversize MIME admitted")
	}
	for i := range decodedBytes/maxDecodedEntry + 1 {
		l.add(key(100+i), mail.Message{Body: large})
	}
	if l.size != decodedBytes || len(l.items) != decodedBytes/maxDecodedEntry {
		t.Fatal(l.size, len(l.items))
	}
}

func TestWarmReadRevalidatesMessage(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := quotaAccount("one")
	const f = "INBOX"
	s := mail.Summary{UID: 1, Validity: 7, Cached: true}
	must(t, c.StorePage(ctx, a, f, Page{Items: []mail.Summary{s}}, true))
	raw := []byte("Content-Type: text/plain\r\n\r\nfirst")
	must(t, c.PutBody(ctx, a, f, s, raw))
	k, _, err := c.bodyRef(ctx, a, f, s)
	must(t, err)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	c.WarmMessage(canceled, a, f, s)
	if _, ok := c.decoded.get(k); ok {
		t.Fatal("canceled warm read")
	}
	_, err = c.db.Exec("UPDATE objects SET touched=1")
	must(t, err)
	c.WarmMessage(ctx, a, f, s)
	var touched int64
	must(t, c.db.QueryRow("SELECT touched FROM objects").Scan(&touched))
	if _, ok := c.decoded.get(k); !ok || touched != 1 {
		t.Fatal("warm read missed or touched disk recency", touched)
	}
	must(t, c.GrantImages(ctx, a, f, s, k.hash))
	s.Seen = true
	m, err := c.Message(ctx, a, f, s)
	must(t, err)
	if m.Body != "first" || !m.RemoteImagesAllowed || !m.Summary.Seen {
		t.Fatal("stale content, grant or summary")
	}
	must(t, c.PutBody(ctx, a, f, s, []byte("Content-Type: text/plain\r\n\r\nsecond")))
	m, err = c.Message(ctx, a, f, s)
	must(t, err)
	if m.Body != "second" || m.RemoteImagesAllowed {
		t.Fatal("replaced MIME reused")
	}
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	if _, err = c.Message(ctx, a, f, s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("evicted MIME reachable", err)
	}
}

func TestDecodedCallerIsolation(t *testing.T) {
	src := mail.Message{Attachments: []mail.Attachment{{Name: "a", Data: []byte("file")}}, InlineImages: map[string][]byte{"cid": []byte("logo")}}
	copy := copyDecoded(src)
	copy.Attachments[0].Data[0] = 'X'
	copy.Attachments[0].Name = "X"
	copy.InlineImages["cid"][0] = 'X'
	delete(copy.InlineImages, "cid")
	if string(src.Attachments[0].Data) != "file" || src.Attachments[0].Name != "a" || string(src.InlineImages["cid"]) != "logo" {
		t.Fatal("shared mutable message content")
	}
}

func BenchmarkReaderDecoded(b *testing.B) {
	c, err := Open(b.TempDir(), testutil.Keys)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	a := quotaAccount("one")
	s := mail.Summary{UID: 1, Validity: 7, Cached: true}
	ctx := b.Context()
	if err := c.StorePage(ctx, a, "INBOX", Page{Items: []mail.Summary{s}}, true); err != nil {
		b.Fatal(err)
	}
	raw := []byte("Content-Type: text/html\r\n\r\n" + strings.Repeat("<p>Synthetic message</p>", 1000))
	if err := c.PutBody(ctx, a, "INBOX", s, raw); err != nil {
		b.Fatal(err)
	}
	c.WarmMessage(ctx, a, "INBOX", s)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := c.Message(ctx, a, "INBOX", s); err != nil {
			b.Fatal(err)
		}
	}
}
