package integration_test

import (
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailsync"
	"github.com/weilence/mailvell/internal/outbox"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestOfflineReplayBeforeFirstSync(t *testing.T) {
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX")
	imapmock.Append(t, srv.User, "INBOX", "Queued", "Body")
	ac, client := mailbox(t, srv)
	dir := t.TempDir()
	ctx := deadline(t)
	withMailbox(t, dir, ac, client, func(disk *mailcache.Cache, queue *outbox.Service) {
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
	withMailbox(t, dir, ac, client, func(disk *mailcache.Cache, queue *outbox.Service) {
		cached, err := disk.LoadFolder(ctx, ac, "INBOX")
		if err != nil || len(cached.Items) != 1 || !cached.Items[0].Seen {
			t.Fatal("optimistic update lost on restart", err)
		}
		events := make(chan mailsync.Event, 1)
		syncer := mailsync.New(mailsync.Options{
			Config: mc.Config{Accounts: []mc.Account{ac}},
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
