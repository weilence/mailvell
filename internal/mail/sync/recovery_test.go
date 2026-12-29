package mailsync

import (
	"net"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestRecoveryDetection(t *testing.T) {
	var s recoveryState
	now := time.Now()
	for _, step := range []struct {
		seconds      int
		online, want bool
	}{
		{0, true, false}, {5, false, false}, {10, true, true}, {15, true, false}, {75, true, true}, {80, true, false},
	} {
		if got := s.observe(now.Add(time.Duration(step.seconds)*time.Second), step.online); got != step.want {
			t.Fatalf("at %d: recovered=%v", step.seconds, got)
		}
	}
}

func TestInboxOnEntry(t *testing.T) {
	p := DefaultPolicy()
	if p.InboxPoll != time.Minute || p.SelectedFolder != time.Minute || p.OtherFolder != 15*time.Minute || p.InboxIdleSafety != 15*time.Minute {
		t.Fatal(p)
	}
	for _, tc := range []struct {
		age                time.Duration
		busy, failed, want bool
	}{
		{10 * time.Second, false, false, false}, {31 * time.Second, false, false, true}, {31 * time.Second, true, false, false}, {31 * time.Second, false, true, false},
	} {
		w := &accountSyncWorker{states: map[string]*folderSyncState{}, requests: map[string]Request{}, watched: map[string]bool{}, access: map[string]uint64{}}
		w.recordSuccess("INBOX", time.Now().Add(-tc.age))
		if tc.busy {
			w.inflight = "INBOX"
		}
		if tc.failed {
			w.recordFailure("INBOX", errTest, time.Now())
		}
		w.setSelected("INBOX")
		if req, ok := w.requests["INBOX"]; ok != tc.want || req.Force != tc.want {
			t.Fatalf("%+v: got %+v", tc, w.requests)
		}
	}
}

func TestRecoveryReconnectsAllIdleInboxes(t *testing.T) {
	srv, roots := imapmock.Scripted(t, imapmock.Options{Caps: []string{"IMAP4rev1", "IDLE"}})
	host, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	srv.CreateFolder("INBOX")
	srv.Append("INBOX", imapmock.NewMessage("before", "body"))
	var cfg mc.Config
	secrets := testutil.Secrets{}
	for _, id := range []string{"a", "b"} {
		cfg.Accounts = append(cfg.Accounts, account.Account{ID: id, Incoming: account.Endpoint{Host: host, Port: port, Security: "TLS", Username: "user"}})
		secrets[account.AccountSecret(id)] = "test"
	}
	updates := make(chan FolderUpdateEvent, 16)
	c := New(Options{Config: cfg, Client: func() mc.Client { return mc.Client{Secrets: secrets, Roots: roots} }, Events: func(ev Event) {
		if e, ok := ev.(FolderUpdateEvent); ok {
			updates <- e
		}
	}})
	defer c.Stop()
	c.StartAll()
	wait := func(count int) {
		t.Helper()
		timeout := time.After(4 * time.Second)
		seen := map[string]bool{}
		for len(seen) < 2 {
			select {
			case e := <-updates:
				if e.Folder == "INBOX" && len(e.Items) == count {
					seen[e.Account.ID] = true
				}
			case <-timeout:
				t.Fatalf("expected %d messages for both accounts, got %v", count, seen)
			}
		}
	}
	wait(1)
	deadline := time.Now().Add(2 * time.Second)
	for srv.IdleCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if srv.IdleCount() < 2 {
		t.Fatal("workers did not enter IDLE")
	}
	srv.Append("INBOX", imapmock.NewMessage("after", "body"))
	c.refreshAfterRecovery()
	wait(2)
}

func TestRecoveryPreservesPendingPageAndChecksLatest(t *testing.T) {
	w := &accountSyncWorker{states: map[string]*folderSyncState{}, requests: map[string]Request{}, watched: map[string]bool{}, access: map[string]uint64{}}
	w.addRequest("INBOX", Request{More: true, Offset: 100})
	w.addRequest("INBOX", Request{Force: true, reconnect: true})
	_, page, ok := w.takeRequest()
	if !ok || !page.more || !page.reconnect || page.offset != 100 {
		t.Fatalf("missing page: %+v", page)
	}
	_, check, ok := w.takeRequest()
	if !ok || check.more || check.reconnect || !check.force {
		t.Fatalf("missing check: %+v", check)
	}
}
