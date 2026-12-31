package storage

import (
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

func TestEnqueueSeenAtomic(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "test"}
	items := []mail.Summary{{UID: 2, Validity: 4, Subject: "Report"}, {UID: 1, Validity: 4, Subject: "Report"}}
	must(t, c.StorePage(ctx, a, "INBOX", Page{Items: items}, true))
	check := func(want int) {
		t.Helper()
		pending, failed, _, err := c.QueueStats(ctx)
		must(t, err)
		if pending != want || failed != 0 {
			t.Fatal(pending, failed)
		}
		res := expectSearch(t, c, a, "INBOX", "Report", []mail.LocalID{2, 1})
		for _, s := range res.Items {
			if s.Seen != (want == 2) {
				t.Fatal(s)
			}
		}
	}
	if err := c.EnqueueSeen(ctx, a, "INBOX", []mail.Summary{items[0], {}}, true); err == nil {
		t.Fatal("accepted an invalid second key")
	}
	check(0)
	must(t, c.EnqueueSeen(ctx, a, "INBOX", items, true))
	check(2)
}
