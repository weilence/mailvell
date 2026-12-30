package imap_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/operations"
	mailsync "github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestGmailIMAPAccountViews(t *testing.T) {
	ctx := t.Context()
	srv, c, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "X-GM-EXT-1", "MOVE"}, ListAttributes: map[string]string{"Everything": "\\All", "Out": "\\Sent", "Bin": "\\Trash", "Junk": "\\Junk", "Stars": "\\Flagged"}})
	for _, f := range []string{"Out", "Stars", "Team Work"} {
		srv.CreateFolder(f)
	}
	msg := imapmock.Message{GmailID: "18446744073709551500", GmailThread: "12345678901234567", GmailLabels: "\\Inbox \\Sent \"Team Work\"", Flags: []string{"\\Flagged"}, Subject: "Cross views", Raw: []byte("Subject: Cross views\r\n\r\nSharedBody")}
	srv.Append("Everything", msg)
	srv.Append("INBOX", imapmock.Message{GmailID: "55"})
	srv.Append("INBOX", msg)
	srv.Append("Bin", imapmock.Message{GmailID: "33", GmailThread: "22", Subject: "Deleted", GmailLabels: "\\Inbox"})
	srv.Append("Junk", imapmock.Message{GmailID: "44", GmailThread: "11", Subject: "Spam"})
	off := 0
	ac.OfflineDays = &off
	dir := t.TempDir()
	db, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	c.IDs = db
	events := make(chan mailsync.Event, 32)
	cfg := mc.Config{Accounts: []account.Account{ac}}
	worker := mailsync.New(mailsync.Options{Client: func() mc.Client { return c }, Cache: func() *storage.Cache { return db }, Config: cfg, Events: func(e mailsync.Event) { events <- e }})
	defer worker.Stop()
	wait := func(folder string) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case ev := <-events:
				switch e := ev.(type) {
				case mailsync.FolderErrorEvent:
					t.Fatal(e.Err, srv.Commands())
				case mailsync.FolderUpdateEvent:
					if e.Folder == folder {
						return
					}
				}
			case <-timeout:
				t.Fatal("timeout", srv.Commands())
			}
		}
	}
	worker.StartAll()
	wait("INBOX")
	load := func(folder string, n int) []mail.Summary {
		t.Helper()
		p, e := db.LoadFolder(ctx, ac, folder)
		if e != nil || len(p.Items) != n {
			t.Fatal(folder, p, e, srv.Commands())
		}
		return p.Items
	}
	hit := load("INBOX", 1)[0]
	if hit.RemoteID != msg.GmailID || hit.RemoteThread != msg.GmailThread || hit.IMAP == nil || hit.IMAP.Folder != "Everything" {
		t.Fatal(hit, srv.Commands())
	}
	raw, err := c.PeekRaw(ctx, ac, "INBOX", hit)
	if err != nil || string(raw) != string(msg.Raw) {
		t.Fatal(err, srv.Commands())
	}
	if err = db.PutBody(ctx, ac, "INBOX", hit, raw); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"Out", "Stars", "Team Work", "Everything"} {
		s := load(folder, 1)[0]
		if s.UID != hit.UID || !s.Cached {
			t.Fatal(folder, s)
		}
	}
	srv.ResetCommands()
	worker.Request(ac.ID, "Out", mailsync.Request{Force: true})
	wait("Out")
	for _, cmd := range srv.Commands() {
		if strings.Contains(cmd, "HEADER.FIELDS") {
			t.Fatal("duplicate headers", cmd)
		}
	}
	for _, folder := range []string{"Bin", "Junk"} {
		worker.Request(ac.ID, folder, mailsync.Request{Force: true})
		wait(folder)
		if load(folder, 1)[0].UID == hit.UID {
			t.Fatal("physical UID collision")
		}
	}
	load("Everything", 1)
	if _, err = db.EnqueueOperation(ctx, ac, "INBOX", hit, storage.ActionSeen, "true"); err != nil {
		t.Fatal(err)
	}
	if !load("Out", 1)[0].Seen {
		t.Fatal("seen not shared")
	}
	service := operations.New(operations.Options{Client: func() mc.Client { return c }, Cache: func() *storage.Cache { return db }, Config: cfg})
	service.Flush(ctx)
	inbox := srv.Messages("INBOX")
	if slices.Contains(inbox[0].Flags, "\\Seen") || !slices.Contains(inbox[1].Flags, "\\Seen") {
		t.Fatal("wrong IMAP target", srv.Commands())
	}
	srv.Update("Everything", 1, func(m *imapmock.Message) { m.GmailLabels = "\\Sent" })
	worker.Request(ac.ID, "INBOX", mailsync.Request{Force: true})
	wait("INBOX")
	load("INBOX", 0)
	load("Team Work", 0)
	load("Out", 1)
	worker.Stop()
	db.Close()
	db, err = storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := db.Search(ctx, ac, "Everything", "SharedBody", 10)
	if err != nil || hits.Total != 1 {
		t.Fatal(err, hits)
	}
}

func TestGmailIMAPRequiresBothCapabilityAndAllMail(t *testing.T) {
	for _, tc := range []struct {
		name      string
		caps      []string
		attribute string
	}{
		{"hidden", []string{"IMAP4rev1", "X-GM-EXT-1"}, ""},
		{"ordinary", []string{"IMAP4rev1"}, "\\All"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, c, ac := mockIMAP(t, imapmock.Options{Caps: tc.caps, ListAttributes: map[string]string{"All Mail": tc.attribute}})
			srv.CreateFolder("All Mail")
			srv.Append("INBOX", imapmock.Message{Subject: "Ordinary"})
			s, err := c.NewSession(t.Context(), ac)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			fs, err := s.Folders(t.Context())
			if err != nil || mail.SharedViews(fs) || s.GmailSource("INBOX") != "" {
				t.Fatal(fs, err)
			}
			p, err := s.ListPage(t.Context(), "INBOX", 0, 100)
			if err != nil || len(p.Items) != 1 || p.Items[0].IMAP != nil {
				t.Fatal(p, err)
			}
		})
	}
}

func TestGmailIMAPSparseLabel(t *testing.T) {
	ctx := t.Context()
	srv, c, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "X-GM-EXT-1"}, ListAttributes: map[string]string{"All": "\\All", "Drafts": "\\Drafts", "Important": "\\Important"}})
	srv.CreateFolder("Old")
	srv.CreateFolder("Drafts")
	srv.CreateFolder("Important")
	srv.Append("All", imapmock.Message{GmailID: "12", GmailThread: "7", GmailLabels: "Old", Subject: "old"})
	srv.Append("All", imapmock.Message{GmailID: "19", GmailThread: "9", GmailLabels: "\\Important", Subject: "important"})
	srv.Append("All", imapmock.Message{GmailID: "23", GmailThread: "11", Flags: []string{"\\Draft"}, Subject: "draft"})
	session, err := c.NewSession(ctx, ac)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err = session.Folders(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := session.GmailPage(ctx, "Old", 2, nil)
	if err != nil || p.More || len(p.Items) != 3 {
		t.Fatal(err, p, srv.Commands())
	}
	for _, s := range p.Items {
		want := map[string]string{"12": "Old", "19": "Important", "23": "Drafts"}[s.RemoteID]
		if !slices.Contains(s.IMAP.Views, want) || !slices.Contains(s.IMAP.Views, "All") {
			t.Fatal(want, s.IMAP.Views)
		}
	}
	srv.Expunge("All", 1)
	p, err = session.GmailPage(ctx, "All", 2, p.Items)
	if err != nil || len(p.Items) != 2 {
		t.Fatal(p, err)
	}
}

func TestGmailIMAPSentOutsideRecentWindow(t *testing.T) {
	ctx := t.Context()
	srv, c, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "X-GM-EXT-1"}, ListAttributes: map[string]string{"ArchiveView": "\\All", "ServerSent": "\\Sent"}})
	srv.CreateFolder("ServerSent")
	for _, id := range []string{"421", "422", "423", "424", "425"} {
		msg := imapmock.Message{GmailID: id, GmailThread: id, Subject: "Server " + id}
		if id < "424" {
			msg.GmailLabels = "\\Sent"
			srv.Append("ServerSent", msg)
		}
		srv.Append("ArchiveView", msg)
	}
	session, err := c.NewSession(ctx, ac)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err = session.Folders(ctx); err != nil {
		t.Fatal(err)
	}
	cache, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	for _, depth := range []int{2, 4} {
		_, known, err := cache.GmailIMAPState(ctx, ac, "ArchiveView", "ServerSent", false)
		if err != nil {
			t.Fatal(err)
		}
		page, err := session.GmailPage(ctx, "ServerSent", depth, known)
		if err != nil {
			t.Fatal(err, srv.Commands())
		}
		if err = cache.StoreGmailIMAP(ctx, ac, "ServerSent", page, known); err != nil {
			t.Fatal(err)
		}
		sent, err := cache.LoadFolder(ctx, ac, "ServerSent")
		if err != nil || len(sent.Items) != min(3, depth) || sent.More != (depth < 3) {
			t.Fatal(sent, err, srv.Commands())
		}
		all, err := cache.LoadFolder(ctx, ac, "ArchiveView")
		if err != nil || len(all.Items) != len(sent.Items)+2 {
			t.Fatal(all, err)
		}
		for _, item := range sent.Items {
			if !slices.ContainsFunc(all.Items, func(s mail.Summary) bool { return s.RemoteID == item.RemoteID && s.UID == item.UID }) {
				t.Fatal("sent message missing from All Mail")
			}
		}
	}
}
