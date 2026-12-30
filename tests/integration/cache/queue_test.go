package cache_test

import (
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestQueuePersistsOrderAndReapply(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c, err := storage.Open(dir, testutil.Keys)
	must(t, err)

	a := account.Account{ID: "a", Incoming: account.Endpoint{Host: "imap.example.org", Port: "993", Username: "user"}}
	b := account.Account{ID: "b", Incoming: account.Endpoint{Host: "other.example.org", Port: "993", Username: "other"}}
	s1 := mail.Summary{UID: 10, Validity: 7, Subject: "one"}
	s2 := mail.Summary{UID: 11, Validity: 7, Subject: "two"}
	other := mail.Summary{UID: 10, Validity: 7, Subject: "other"}
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Items: []mail.Summary{s1, s2}}, true))
	must(t, c.StorePage(ctx, b, "INBOX", storage.Page{Items: []mail.Summary{other}}, true))

	op1, err := c.EnqueueOperation(ctx, a, "INBOX", s1, storage.ActionSeen, "true")
	must(t, err)
	if op1.Seq == 0 || op1.Scope != storage.Scope(a) || op1.AccountID != a.ID || op1.Folder != "INBOX" || op1.Validity != 7 || op1.UID != 10 || op1.Action != storage.ActionSeen || op1.Target != "true" {
		t.Fatalf("wrong queued operation %+v", op1)
	}
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 2 || !page.Items[1].Seen || page.Items[0].Seen {
		t.Fatalf("seen intent not applied optimistically: %+v", page.Items)
	}
	op2, err := c.EnqueueOperation(ctx, a, "INBOX", s1, storage.ActionMove, "Archive")
	must(t, err)
	if op2.Seq <= op1.Seq {
		t.Fatalf("operations out of order: %d then %d", op1.Seq, op2.Seq)
	}
	op3, err := c.EnqueueOperation(ctx, b, "INBOX", other, storage.ActionSeen, "true")
	must(t, err)
	if op3.Seq <= op2.Seq || op3.Scope == op1.Scope {
		t.Fatalf("account scope not isolated: %+v %+v", op1, op3)
	}
	page, err = c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].UID != 11 {
		t.Fatalf("move intent not applied optimistically: %+v", page.Items)
	}
	page, err = c.Load(ctx, b, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || !page.Items[0].Seen {
		t.Fatalf("second account not applied: %+v", page.Items)
	}
	must(t, c.Close())

	c, err = storage.Open(dir, testutil.Keys)
	must(t, err)
	defer c.Close()
	ops, err := c.Operations(ctx)
	must(t, err)
	if len(ops) != 3 || ops[0] != op1 || ops[1] != op2 || ops[2] != op3 {
		t.Fatalf("queue changed across reopen: %+v", ops)
	}
	if ops[0].Failed || ops[0].Reason != "" {
		t.Fatalf("new operation reported failed: %+v", ops[0])
	}
	changed := a
	changed.Incoming.Username = "else"
	if storage.Scope(changed) == op1.Scope {
		t.Fatal("login change kept the same cache scope")
	}

	// A full refresh can briefly restore stale flags or the moved message.
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Items: []mail.Summary{s1, s2}}, true))
	must(t, c.ReapplyQueue(ctx, a))
	page, err = c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].UID != 11 || page.Items[0].Seen {
		t.Fatalf("queued intent lost after refresh: %+v", page.Items)
	}

	// Reapplying one account's queue never changes another account.
	must(t, c.StorePage(ctx, b, "INBOX", storage.Page{Items: []mail.Summary{other}}, true))
	must(t, c.ReapplyQueue(ctx, a))
	page, err = c.Load(ctx, b, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].Seen {
		t.Fatalf("other account queue leaked: %+v", page.Items)
	}
	must(t, c.ReapplyQueue(ctx, b))
	page, err = c.Load(ctx, b, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || !page.Items[0].Seen {
		t.Fatalf("account queue not applied: %+v", page.Items)
	}
}

func TestQueueCompleteFailRetryAbandon(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	a := account.Account{ID: "a"}
	s1 := mail.Summary{UID: 1, Validity: 2, Subject: "one"}
	s2 := mail.Summary{UID: 2, Validity: 2, Subject: "two"}
	c, err := storage.Open(dir, testutil.Keys)
	must(t, err)
	must(t, c.StorePage(ctx, a, "INBOX", storage.Page{Items: []mail.Summary{s2, s1}}, true))
	op1, err := c.EnqueueOperation(ctx, a, "INBOX", s1, storage.ActionSeen, "true")
	must(t, err)
	op2, err := c.EnqueueOperation(ctx, a, "INBOX", s2, storage.ActionMove, "Archive")
	must(t, err)
	pending, failed, reason, err := c.QueueStats(ctx)
	must(t, err)
	if pending != 2 || failed != 0 || reason != "" {
		t.Fatalf("initial stats %d/%d %q", pending, failed, reason)
	}
	must(t, c.FailOperation(ctx, op1, "服务器不支持安全移动（需要 MOVE 或 UIDPLUS）"))
	pending, failed, reason, err = c.QueueStats(ctx)
	must(t, err)
	if pending != 1 || failed != 1 || reason != "服务器不支持安全移动（需要 MOVE 或 UIDPLUS）" {
		t.Fatalf("failed stats %d/%d %q", pending, failed, reason)
	}
	must(t, c.Close())
	c, err = storage.Open(dir, testutil.Keys)
	must(t, err)
	defer c.Close()
	ops, err := c.Operations(ctx)
	must(t, err)
	if len(ops) != 2 || !ops[0].Failed || ops[0].Reason == "" || ops[1].Failed {
		t.Fatalf("failure not persisted: %+v", ops)
	}
	must(t, c.RetryFailed(ctx))
	ops, err = c.Operations(ctx)
	must(t, err)
	if ops[0].Failed || ops[0].Reason != "" {
		t.Fatalf("retry kept failed state: %+v", ops[0])
	}
	must(t, c.FailOperation(ctx, op1, "目标文件夹不存在：Archive"))
	must(t, c.AbandonOperation(ctx, op1.Seq))
	ops, err = c.Operations(ctx)
	must(t, err)
	if len(ops) != 1 || ops[0].Seq != op2.Seq {
		t.Fatalf("abandon changed remaining operations: %+v", ops)
	}
	// Completing removes the intent and keeps the optimistic cache result.
	must(t, c.CompleteOperation(ctx, op2))
	must(t, c.CompleteOperation(ctx, op2))
	pending, failed, reason, err = c.QueueStats(ctx)
	must(t, err)
	if pending != 0 || failed != 0 || reason != "" {
		t.Fatalf("completed queue not clean %d/%d %q", pending, failed, reason)
	}
	page, err := c.Load(ctx, a, "INBOX", 0, 10)
	must(t, err)
	if len(page.Items) != 1 || page.Items[0].UID != 1 || !page.Items[0].Seen {
		t.Fatalf("completed operations lost cache result: %+v", page.Items)
	}
	// Failed operations are cleaned together without touching pending ones.
	op3, err := c.EnqueueOperation(ctx, a, "INBOX", s1, storage.ActionSeen, "false")
	must(t, err)
	op4, err := c.EnqueueOperation(ctx, a, "INBOX", s1, storage.ActionSeen, "true")
	must(t, err)
	must(t, c.FailOperation(ctx, op3, "first reason"))
	must(t, c.FailOperation(ctx, op4, "second reason"))
	pending, failed, reason, err = c.QueueStats(ctx)
	must(t, err)
	if pending != 0 || failed != 2 || reason != "first reason；second reason" {
		t.Fatalf("combined failure stats %d/%d %q", pending, failed, reason)
	}
	must(t, c.AbandonFailed(ctx))
	ops, err = c.Operations(ctx)
	must(t, err)
	if len(ops) != 0 {
		t.Fatalf("failed operations remained: %+v", ops)
	}
}

func TestQueueRejectsInvalidIntent(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	a := account.Account{ID: "a"}
	s := mail.Summary{UID: 1, Validity: 2}
	for _, tc := range []struct {
		folder, action, target string
		summary                mail.Summary
	}{
		{"INBOX", storage.ActionSeen, "maybe", s},
		{"INBOX", storage.ActionMove, "", s},
		{"INBOX", storage.ActionMove, "INBOX", s},
		{"INBOX", "flag", "true", s},
		{"", storage.ActionSeen, "true", s},
		{"INBOX", storage.ActionSeen, "true", mail.Summary{UID: 1}},
		{"INBOX", storage.ActionSeen, "true", mail.Summary{Validity: 2}},
	} {
		if _, err := c.EnqueueOperation(ctx, a, tc.folder, tc.summary, tc.action, tc.target); err == nil {
			t.Fatalf("accepted invalid intent %+v", tc)
		}
	}
	ops, err := c.Operations(ctx)
	must(t, err)
	if len(ops) != 0 {
		t.Fatalf("invalid intent stored: %+v", ops)
	}
}
