package mailsync

import (
	"testing"
	"time"
)

func TestContinuationYieldsToUserAndDueFolder(t *testing.T) {
	now := time.Now()
	w := &accountSyncWorker{
		watched: map[string]bool{"INBOX": true, "archive": true, "new": true},
		states: map[string]*folderSyncState{
			"INBOX":   {continuing: true, lastSuccess: now},
			"archive": {continuing: true, lastSuccess: now.Add(-time.Second)},
		},
		requests:  map[string]Request{"manual": {Force: true, Priority: 3}},
		foldersAt: now,
	}
	for _, want := range []string{"manual", "new", "archive", "INBOX"} {
		task, ok := w.nextTask(now)
		if !ok || task.folder != want {
			t.Fatal(want, task)
		}
		if task.req.continuation != (want == "archive" || want == "INBOX") {
			t.Fatal(task)
		}
		w.clearInflight(want)
		w.states[want] = &folderSyncState{lastSuccess: now}
	}
}
