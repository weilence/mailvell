package mailsync

import (
	"slices"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestPrefetchBatchUsesAccountOfflineWindow(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	mk := func(uid int, ageDays int, size int64, cached bool) mc.Summary {
		return mc.Summary{UID: imap.UID(uid), Date: now.AddDate(0, 0, -ageDays), Size: size, Cached: cached}
	}
	items := []mc.Summary{
		mk(1, 0, 1024, false),
		mk(2, 8, 1024, false),
		mk(3, 31, 1024, false),
		mk(4, 91, 1024, false),
		mk(5, 1, 1024, true),
		mk(6, 1, 6<<20, false),
	}
	uids := func(list []mc.Summary) []imap.UID {
		var out []imap.UID
		for _, s := range list {
			out = append(out, s.UID)
		}
		return out
	}
	for _, tc := range []struct {
		days int
		want []imap.UID
	}{
		{0, nil},
		{7, []imap.UID{1}},
		{30, []imap.UID{1, 2}},
		{90, []imap.UID{1, 2, 3}},
		{180, []imap.UID{1, 2, 3, 4}},
		{365, []imap.UID{1, 2, 3, 4}},
	} {
		got := PrefetchBatch(items, tc.days, now)
		if !slices.Equal(uids(got), tc.want) {
			t.Fatalf("offline window %d picked %v, want %v", tc.days, uids(got), tc.want)
		}
	}
	// The fixed per-batch limits stay in place: at most 100 messages and
	// 25 MiB, with messages larger than 5 MiB left for on-demand download.
	many := make([]mc.Summary, 150)
	for i := range many {
		many[i] = mk(i+1, 0, 1024, false)
	}
	if got := PrefetchBatch(many, 90, now); len(got) != 100 {
		t.Fatalf("batch limit: %d messages", len(got))
	}
	big := make([]mc.Summary, 6)
	for i := range big {
		big[i] = mk(i+1, 0, 5<<20, false)
	}
	if got := PrefetchBatch(big, 90, now); len(got) != 5 {
		t.Fatalf("batch size limit: %d messages", len(got))
	}
}
