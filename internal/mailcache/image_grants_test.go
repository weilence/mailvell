package mailcache

import (
	"database/sql"
	"errors"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"testing"
)

func TestImageGrantIsolationAndEviction(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a, b := quotaAccount("a"), quotaAccount("b")
	otherServer := a
	otherServer.Incoming.Host = "other.example.org"
	s := mc.Summary{UID: 1, Validity: 3}
	next := mc.Summary{UID: 2, Validity: 3}
	raw := []byte("Content-Type: text/html\r\n\r\n<img src='https://example.org/p'>")
	type target struct {
		a      mc.Account
		folder string
	}
	boxes := []target{{a, "INBOX"}, {b, "INBOX"}, {a, "Archive"}, {otherServer, "INBOX"}}
	for _, box := range boxes {
		must(t, c.StorePage(ctx, box.a, box.folder, Page{Items: []mc.Summary{next, s}}, true))
		for _, m := range []mc.Summary{next, s} {
			must(t, c.PutBody(ctx, box.a, box.folder, m, raw))
		}
	}
	check := func(a mc.Account, folder string, m mc.Summary, want bool) {
		t.Helper()
		msg, err := c.Message(ctx, a, folder, m)
		must(t, err)
		if msg.RemoteImagesAllowed != want {
			t.Fatalf("grant for %s %s %d: want %v", a.ID, folder, m.UID, want)
		}
	}
	must(t, c.GrantImages(ctx, a, "INBOX", s))
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	for i, box := range boxes {
		check(box.a, box.folder, s, i == 0)
		check(box.a, box.folder, next, false)
	}
	must(t, c.GrantImages(ctx, b, "INBOX", s))
	c.SetCacheLimit(a, 1)
	must(t, c.Trim(ctx))
	if err := c.GrantImages(ctx, a, "INBOX", s); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("evicted body", err)
	}
	c.SetCacheLimit(a, 0)
	must(t, c.PutBody(ctx, a, "INBOX", s, raw))
	check(a, "INBOX", s, false)
	check(b, "INBOX", s, true)
	must(t, c.PutBody(ctx, b, "INBOX", s, append(raw, '!')))
	check(b, "INBOX", s, false)
	must(t, c.GrantImages(ctx, b, "INBOX", s))
	changed := s
	changed.Validity++
	must(t, c.StorePage(ctx, b, "INBOX", Page{Validity: changed.Validity, Items: []mc.Summary{changed}}, true))
	must(t, c.PutBody(ctx, b, "INBOX", changed, raw))
	check(b, "INBOX", changed, false)
}
