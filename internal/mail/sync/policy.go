package mailsync

import (
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Policy keeps background timing explicit and testable. Folder message
// freshness and folder-list metadata freshness are deliberately separate.
type Policy struct {
	InboxIdleSafety time.Duration
	InboxPoll       time.Duration
	SelectedFolder  time.Duration
	OtherFolder     time.Duration
	FolderListFresh time.Duration
	JobTimeout      time.Duration
	BackoffBase     time.Duration
	BackoffMax      time.Duration
	IdleWait        time.Duration
}

func DefaultPolicy() Policy {
	return PolicyFromSettings(mc.DefaultSyncSettings())
}

func PolicyFromSettings(settings mc.SyncSettings) Policy {
	return Policy{
		InboxIdleSafety: time.Duration(settings.InboxIdleSafetySeconds) * time.Second,
		InboxPoll:       time.Duration(settings.InboxPollSeconds) * time.Second,
		SelectedFolder:  time.Duration(settings.SelectedFolderSeconds) * time.Second,
		OtherFolder:     time.Duration(settings.OtherFolderSeconds) * time.Second,
		FolderListFresh: time.Duration(settings.FolderListSeconds) * time.Second,
		JobTimeout:      time.Duration(settings.JobTimeoutSeconds) * time.Second,
		BackoffBase:     time.Duration(settings.BackoffBaseSeconds) * time.Second,
		BackoffMax:      time.Duration(settings.BackoffMaxSeconds) * time.Second,
		IdleWait:        time.Duration(settings.IdleWaitSeconds) * time.Second,
	}
}

func folderPriority(folder, selected string) int {
	if folder == "INBOX" {
		return 0
	}
	if folder == selected {
		return 1
	}
	return 2
}

func folderDue(st *folderSyncState, now time.Time, fresh time.Duration) time.Time {
	if st == nil {
		return now
	}
	if st.lastError != nil {
		if st.nextAttempt.IsZero() {
			return now
		}
		return st.nextAttempt
	}
	if st.lastSuccess.IsZero() {
		return now
	}
	return st.lastSuccess.Add(fresh)
}

func backoffDuration(p Policy, failures int) time.Duration {
	delay := p.BackoffBase
	if delay <= 0 {
		delay = time.Second
	}
	for i := 1; i < failures; i++ {
		delay *= 2
		if p.BackoffMax > 0 && delay >= p.BackoffMax {
			break
		}
	}
	if p.BackoffMax > 0 && delay > p.BackoffMax {
		delay = p.BackoffMax
	}
	return delay
}
