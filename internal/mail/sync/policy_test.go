package mailsync

import (
	"testing"
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestPolicyFromSettingsAndBackoff(t *testing.T) {
	settings := mc.SyncSettings{
		InboxIdleSafetySeconds: 900, InboxPollSeconds: 180, SelectedFolderSeconds: 180,
		OtherFolderSeconds: 900, FolderListSeconds: 900, JobTimeoutSeconds: 180,
		BackoffBaseSeconds: 5, BackoffMaxSeconds: 300, IdleWaitSeconds: 1200,
	}
	p := PolicyFromSettings(settings)
	if p.InboxIdleSafety != 900*time.Second || p.InboxPoll != 180*time.Second ||
		p.SelectedFolder != 180*time.Second || p.OtherFolder != 900*time.Second ||
		p.FolderListFresh != 900*time.Second || p.JobTimeout != 180*time.Second ||
		p.BackoffBase != 5*time.Second || p.BackoffMax != 300*time.Second || p.IdleWait != 1200*time.Second {
		t.Fatalf("policy conversion lost a field: %+v", p)
	}
	if got := backoffDuration(p, 0); got != 5*time.Second {
		t.Fatalf("first backoff = %v", got)
	}
	if got := backoffDuration(p, 3); got != 20*time.Second {
		t.Fatalf("third backoff = %v", got)
	}
	if got := backoffDuration(p, 20); got != 300*time.Second {
		t.Fatalf("capped backoff = %v", got)
	}
	defaults := DefaultPolicy()
	if defaults.InboxIdleSafety != 900*time.Second || defaults.BackoffMax != 300*time.Second {
		t.Fatalf("default policy changed: %+v", defaults)
	}
}

func TestFolderPriorityAndDue(t *testing.T) {
	if folderPriority("INBOX", "Archive") != 0 || folderPriority("Archive", "Archive") != 1 || folderPriority("Notes", "Archive") != 2 {
		t.Fatal("folder role priority changed")
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := folderDue(nil, now, time.Minute); !got.Equal(now) {
		t.Fatalf("unknown folder due = %v", got)
	}
	failed := now.Add(-time.Minute)
	st := &folderSyncState{lastAttempt: now.Add(-time.Minute), lastSuccess: now.Add(-time.Hour), lastError: errTest, failures: 1, nextAttempt: failed.Add(10 * time.Second)}
	if got := folderDue(st, now, time.Minute); !got.Equal(failed.Add(10 * time.Second)) {
		t.Fatalf("failed folder ignores backoff: %v", got)
	}
	st.lastError = nil
	st.lastSuccess = now.Add(-30 * time.Second)
	if got := folderDue(st, now, time.Minute); !got.Equal(st.lastSuccess.Add(time.Minute)) {
		t.Fatalf("fresh folder due = %v", got)
	}
}

var errTest = &testError{}

type testError struct{}

func (*testError) Error() string { return "test failure" }
