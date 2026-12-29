package integration_test

import (
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail/operations"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailsync"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestFailedOperationBlocksLaterIntentAcrossRestart(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}}, false, "INBOX")
	imapmock.Append(t, srv.User, "INBOX", "First", "Body")
	imapmock.Append(t, srv.User, "INBOX", "Second", "Body")
	ac, client := mailbox(t, srv)
	ctx, dir := deadline(t), t.TempDir()
	items, err := client.List(ctx, ac, "INBOX", 0, 100)
	if err != nil || len(items) != 2 {
		t.Fatal("list fixtures", err)
	}
	withOperations(t, dir, ac, client, func(db *mailcache.Cache, _ *operations.Service) {
		op, err := db.EnqueueOperation(ctx, ac, "INBOX", items[0], mailcache.ActionSeen, "false")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.FailOperation(ctx, op, "模拟服务器拒绝"); err != nil {
			t.Fatal(err)
		}
	})
	withOperations(t, dir, ac, client, func(db *mailcache.Cache, queue *operations.Service) {
		for _, item := range items {
			if err := queue.Enqueue(ctx, ac, "INBOX", item, mailcache.ActionSeen, "true"); err != nil {
				t.Fatal(err)
			}
		}
		queue.Flush(ctx)
		ops, err := db.Operations(ctx)
		if err != nil || len(ops) != 2 || !ops[0].Failed || !ops[1].Failed || ops[1].UID != items[0].UID {
			t.Fatalf("expected both changes to the first message blocked, got %v, %v", ops, err)
		}
		remote, err := client.List(ctx, ac, "INBOX", 0, 100)
		if err != nil || len(remote) != 2 || remote[0].Seen || !remote[1].Seen {
			t.Fatal("only the independent message should have changed", err)
		}
		if err := queue.RetryFailed(ctx); err != nil {
			t.Fatal(err)
		}
		queue.Flush(ctx)
		remote, err = client.List(ctx, ac, "INBOX", 0, 100)
		if err != nil || len(remote) != 2 || !remote[0].Seen || !remote[1].Seen {
			t.Fatal("retry must preserve the latest intent", err)
		}
		if ops, err := db.Operations(ctx); err != nil || len(ops) != 0 {
			t.Fatal("queue not drained", err)
		}
	})
}

func TestOfflineReplayBeforeFirstSync(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX")
	imapmock.Append(t, srv.User, "INBOX", "Queued", "Body")
	ac, client := mailbox(t, srv)
	dir := t.TempDir()
	ctx := deadline(t)
	withOperations(t, dir, ac, client, func(disk *mailcache.Cache, queue *operations.Service) {
		page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
		if err != nil || len(page.Items) != 1 {
			t.Fatal(page, err)
		}
		if err = disk.StorePage(ctx, ac, "INBOX", mailcache.Page{Items: page.Items, Validity: page.Validity}, true); err != nil {
			t.Fatal(err)
		}
		if err = queue.Enqueue(ctx, ac, "INBOX", page.Items[0], mailcache.ActionSeen, "true"); err != nil {
			t.Fatal(err)
		}
		remote, err := client.List(ctx, ac, "INBOX", 0, 100)
		if err != nil || len(remote) != 1 || remote[0].Seen {
			t.Fatal("offline write reached server", err)
		}
	})
	withOperations(t, dir, ac, client, func(disk *mailcache.Cache, queue *operations.Service) {
		cached, err := disk.LoadFolder(ctx, ac, "INBOX")
		if err != nil || len(cached.Items) != 1 || !cached.Items[0].Seen {
			t.Fatal("optimistic update lost on restart", err)
		}
		events := make(chan mailsync.Event, 1)
		syncer := mailsync.New(mailsync.Options{
			Config: mc.Config{Accounts: []account.Account{ac}},
			Client: func() mc.Client { return client },
			Cache:  func() *mailcache.Cache { return disk },
			Queue:  queue,
			Events: func(e mailsync.Event) {
				switch e.(type) {
				case mailsync.FolderErrorEvent, mailsync.FolderUpdateEvent:
					select {
					case events <- e:
					default:
					}
				}
			},
		})
		syncer.StartAll()
		defer syncer.Stop()
		select {
		case event := <-events:
			result, ok := event.(mailsync.FolderUpdateEvent)
			if !ok || result.Folder != "INBOX" || len(result.Items) != 1 || !result.Items[0].Seen {
				t.Fatalf("first sync lost queued change: %+v", event)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if ops, err := disk.Operations(ctx); err != nil || len(ops) != 0 {
			t.Fatal("queue not drained", ops, err)
		}
		remote, err := client.List(ctx, ac, "INBOX", 0, 100)
		if err != nil || len(remote) != 1 || !remote[0].Seen {
			t.Fatal("seen state not replayed", err)
		}
	})
}
