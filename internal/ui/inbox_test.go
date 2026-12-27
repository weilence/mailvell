package ui

import (
	"testing"
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestInboxLabels(t *testing.T) {
	labels := FolderLabels([]mc.Folder{{Name: "Archive"}, {Name: "归档"}, {Name: "INBOX"}, {Name: "Drafts-Server", Drafts: true}, {Name: "Team/Updates"}})
	for path, want := range map[string]string{"Archive": "Archive", "归档": "归档", "INBOX": "收件箱", "Drafts-Server": "草稿箱", "Team/Updates": "Team/Updates"} {
		if labels[path] != want {
			t.Errorf("%s displayed as %s", path, labels[path])
		}
	}
	now := time.Date(2026, 1, 1, 10, 5, 0, 0, time.Local)
	for days, want := range map[int]string{0: "10:05", -1: "昨天", -2: "2025/12/30", 1: "1月2日"} {
		if got := ListDate(now.AddDate(0, 0, days), now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
