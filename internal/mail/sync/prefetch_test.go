package mailsync

import (
	"slices"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/mail"
)

func TestPrefetchBatchUsesAccountOfflineWindow(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	mk := func(uid int, ageDays int, size int64, cached bool) mail.Summary {
		return mail.Summary{UID: mail.LocalID(uid), Date: now.AddDate(0, 0, -ageDays), Size: size, Cached: cached}
	}
	items := []mail.Summary{
		mk(1, 0, 1024, false),
		mk(2, 8, 1024, false),
		mk(3, 31, 1024, false),
		mk(4, 91, 1024, false),
		mk(5, 1, 1024, true),
		mk(6, 1, 6<<20, false),
	}
	uids := func(list []mail.Summary) []mail.LocalID {
		var out []mail.LocalID
		for _, s := range list {
			out = append(out, s.UID)
		}
		return out
	}
	for _, tc := range []struct {
		days int
		want []mail.LocalID
	}{
		{0, nil},
		{7, []mail.LocalID{1}},
		{30, []mail.LocalID{1, 2}},
		{90, []mail.LocalID{1, 2, 3}},
		{180, []mail.LocalID{1, 2, 3, 4}},
		{365, []mail.LocalID{1, 2, 3, 4}},
	} {
		got := PrefetchBatch(items, tc.days, now)
		if !slices.Equal(uids(got), tc.want) {
			t.Fatalf("offline window %d picked %v, want %v", tc.days, uids(got), tc.want)
		}
	}
	// The fixed per-batch limits stay in place: at most 100 messages and
	// 25 MiB, with messages larger than 5 MiB left for on-demand download.
	many := make([]mail.Summary, 150)
	for i := range many {
		many[i] = mk(i+1, 0, 1024, false)
	}
	if got := PrefetchBatch(many, 90, now); len(got) != 100 {
		t.Fatalf("batch limit: %d messages", len(got))
	}
	big := make([]mail.Summary, 6)
	for i := range big {
		big[i] = mk(i+1, 0, 5<<20, false)
	}
	if got := PrefetchBatch(big, 90, now); len(got) != 5 {
		t.Fatalf("batch size limit: %d messages", len(got))
	}
}
