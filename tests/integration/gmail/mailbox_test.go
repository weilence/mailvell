package gmail_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/operations"
	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/mailcache"
	"github.com/weilence/mailvell/internal/protocol"

	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailsync"
	"github.com/weilence/mailvell/internal/testutil"
	"golang.org/x/oauth2"
)

type transport struct{ handler http.Handler }

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "gmail.googleapis.com" || r.Header.Get("Authorization") != "Bearer synthetic" {
		return nil, errors.New("unexpected request")
	}
	w := httptest.NewRecorder()
	t.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

// This package has its own test binary. Trap every request, including any
// accidental token refresh, without exposing a configurable token destination.
func mailbox(t *testing.T, handler http.HandlerFunc) (mc.Client, account.Account) {
	t.Helper()
	prev := http.DefaultTransport
	http.DefaultTransport = transport{handler}
	t.Cleanup(func() { http.DefaultTransport = prev })
	a := account.Account{ID: "one", Email: "test@example.org", Grant: mailauth.Grant{Provider: mailauth.Google, ID: "grant"}}
	manager := mailauth.New(testutil.Secrets{})
	err := manager.Install(t.Context(), mailauth.Grant{}, a.Grant, &oauth2.Token{AccessToken: "synthetic", Expiry: time.Now().Add(time.Hour)}, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return mc.Client{OAuth: manager}, a
}

func openCache(t *testing.T, dir string) *mailcache.Cache {
	t.Helper()
	c, err := mailcache.OpenCurrent(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLabelsHistoryAndOfflineReplay(t *testing.T) {
	const id = "ff00112233445566778899"
	const raw = "Subject: Sample\r\nContent-Type: text/plain\r\n\r\nBody"
	var changed, expired atomic.Bool
	var writes atomic.Int32
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		path := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/")
		switch path {
		case "labels":
			fmt.Fprint(w, `{"labels":[{"id":"Label_2","type":"user","name":"Team/News"},{"id":"INBOX","type":"system"},{"id":"SENT","type":"system"},{"id":"UNREAD","type":"system"}]}`)
		case "profile":
			fmt.Fprint(w, `{"emailAddress":"test@example.org","historyId":"90071992547409930"}`)
		case "messages":
			if q.Get("q") != "" && q.Get("q") != "from:team is:unread" {
				t.Error("wrong query")
			}
			if q.Get("pageToken") == "next" {
				fmt.Fprint(w, `{"messages":[{"id":"older"}]}`)
				return
			}
			fmt.Fprintf(w, `{"messages":[{"id":%q}],"nextPageToken":"next"}`, id)
		case "messages/" + id, "messages/older":
			key := strings.TrimPrefix(path, "messages/")
			if q.Get("format") == "raw" {
				fmt.Fprintf(w, `{"id":%q,"raw":%q}`, key, base64.RawURLEncoding.EncodeToString([]byte(raw)))
				return
			}
			if q.Get("format") != "metadata" {
				t.Error("unexpected format")
			}
			stamp := "2000"
			if key == "older" {
				stamp = "1000"
				if changed.Load() {
					w.WriteHeader(404)
					return
				}
			}
			labels := []string{"INBOX", "Label_2"}
			if !changed.Load() {
				labels = append(labels, "UNREAD")
			}
			json.NewEncoder(w).Encode(map[string]any{"id": key, "internalDate": stamp, "threadId": "same", "labelIds": labels, "payload": map[string]any{"headers": []map[string]string{{"name": "Subject", "value": "Sample"}, {"name": "Message-ID", "value": "<abc@example.org>"}}}})
		case "history":
			if expired.Load() {
				w.WriteHeader(404)
				return
			}
			if q.Get("startHistoryId") != "90071992547409930" {
				t.Error("wrong baseline")
			}
			if q.Get("pageToken") == "" {
				fmt.Fprintf(w, `{"history":[{"labelsRemoved":[{"message":{"id":%q}}]}],"nextPageToken":"more"}`, id)
				return
			}
			fmt.Fprint(w, `{"history":[{"messagesDeleted":[{"message":{"id":"older"}}]}],"historyId":"90071992547409939"}`)
		case "messages/" + id + "/modify":
			var op struct{ AddLabelIds, RemoveLabelIds []string }
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil || r.Method != "POST" || len(op.AddLabelIds) != 0 || len(op.RemoveLabelIds) != 1 || op.RemoveLabelIds[0] != "INBOX" {
				t.Error("wrong archive", op, err)
			}
			writes.Add(1)
		default:
			t.Errorf("unexpected path %q", path)
			w.WriteHeader(500)
		}
	})
	ctx := t.Context()
	dir := t.TempDir()
	db := openCache(t, dir)
	defer func() { db.Close() }()
	client.IDs = db
	old := a
	old.Grant = mailauth.Grant{}
	if old.Protocol() != account.IMAP || mailcache.Scope(old) == mailcache.Scope(a) {
		t.Fatal("protocol collision")
	}
	folders, err := client.Folders(ctx, a)
	if err != nil || len(folders) != 5 || folders[0].Name != "INBOX" || folders[3].Display != "News" || folders[3].Name != "Label_2" || folders[3].ParentID != folders[4].Name || folders[4].Display != "Team" || folders[4].Selectable || protocol.Special(folders, "archive") != "ALL" {
		t.Fatal(folders, err)
	}
	session, err := client.Backend(a).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, err := session.Page(ctx, "INBOX", protocol.PageRequest{Limit: 1})
	if err != nil || len(first.Items) != 1 || first.Items[0].RemoteID != id || first.Items[0].RemoteThread != "same" || first.Items[0].Seen || first.Items[0].MessageID != "abc@example.org" {
		t.Fatal(first, err)
	}
	s := first.Items[0]
	store := func(p protocol.FolderPage, first bool) {
		t.Helper()
		if err := db.StorePage(ctx, a, "INBOX", mailcache.Page{Items: p.Items, More: p.More, Validity: p.Validity, Cursor: p.Cursor, NextPage: p.NextPage}, first); err != nil {
			t.Fatal(err)
		}
	}
	store(first, true)
	msg, err := client.Read(ctx, a, "INBOX", s)
	if err != nil || msg.Body != "Body" {
		t.Fatal("read", err)
	}
	if err = db.PutBody(ctx, a, "INBOX", s, msg.Raw); err != nil {
		t.Fatal(err)
	}
	hits, err := client.Backend(a).(protocol.RemoteSearcher).Search(ctx, "Label_2", "from:team is:unread")
	if err != nil || len(hits.Items) != 1 || hits.Items[0].UID != s.UID {
		t.Fatal(hits, err)
	}
	if err = db.PutSearchBody(ctx, a, "Label_2", hits.Items[0], msg.Raw); err != nil {
		t.Fatal(err)
	}
	session.Close()
	db.Close()
	db = openCache(t, dir)
	client.IDs = db
	token, err := db.PageToken(ctx, a, "INBOX")
	if err != nil || token != "next" {
		t.Fatal(token, err)
	}
	session, err = client.Backend(a).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	older, err := session.Page(ctx, "INBOX", protocol.PageRequest{Offset: 1, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	store(older, false)
	loaded, err := db.LoadFolder(ctx, a, "INBOX")
	if err != nil || len(loaded.Items) != 2 || loaded.Items[0].RemoteID != id || !loaded.Items[0].Cached {
		t.Fatal(loaded, err)
	}
	state, ok, err := db.State(ctx, a, "INBOX")
	if err != nil || !ok || state.NextPage != "" {
		t.Fatal(state, err)
	}
	changed.Store(true)
	delta, err := session.Sync(ctx, "INBOX", state, 100)
	if err != nil || delta.Full || len(delta.Removed) != 1 {
		t.Fatal(delta, err)
	}
	if err = db.ApplySync(ctx, a, "INBOX", delta); err != nil {
		t.Fatal(err)
	}
	loaded, err = db.LoadFolder(ctx, a, "INBOX")
	if err != nil || len(loaded.Items) != 1 || !loaded.Items[0].Seen || !loaded.Items[0].Cached {
		t.Fatal(loaded, err)
	}
	state, ok, err = db.State(ctx, a, "INBOX")
	if err != nil || !ok || state.Cursor != "90071992547409939" {
		t.Fatal(state, err)
	}
	expired.Store(true)
	delta, err = session.Sync(ctx, "INBOX", state, 100)
	if err != nil || !delta.Full {
		t.Fatal("expired cursor", delta, err)
	}
	if _, err = db.EnqueueOperation(ctx, a, "INBOX", s, mailcache.ActionMove, "ALL"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = openCache(t, dir)
	client.IDs = db
	service := operations.New(operations.Options{Client: func() mc.Client { return client }, Cache: func() *mailcache.Cache { return db }, Config: mc.Config{Accounts: []account.Account{a}}})
	service.Flush(ctx)
	service.Flush(ctx)
	ops, err := db.Operations(ctx)
	if err != nil || len(ops) != 0 || writes.Load() != 1 {
		t.Fatal(ops, err, writes.Load())
	}
}

func TestCoordinatorStartsWithoutIMAP(t *testing.T) {
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/labels":
			fmt.Fprint(w, `{"labels":[{"id":"INBOX","type":"system"}]}`)
		case "/gmail/v1/users/me/profile":
			fmt.Fprint(w, `{"emailAddress":"test@example.org","historyId":"first"}`)
		case "/gmail/v1/users/me/labels/INBOX":
			fmt.Fprint(w, `{"messagesUnread":0}`)
		case "/gmail/v1/users/me/messages":
			if r.URL.Query().Get("labelIds") == "UNREAD" {
				fmt.Fprint(w, "{}")
				return
			}
			if r.URL.Query().Get("labelIds") != "INBOX" {
				t.Error("wrong folder")
			}
			fmt.Fprint(w, `{"messages":[{"id":"abc"}]}`)
		case "/gmail/v1/users/me/messages/abc":
			fmt.Fprint(w, `{"id":"abc","internalDate":"2000","labelIds":["INBOX"]}`)
		case "/gmail/v1/users/me/history":
			fmt.Fprint(w, `{"historyId":"second"}`)
		default:
			t.Error("unexpected route")
			w.WriteHeader(500)
		}
	})
	db := openCache(t, t.TempDir())
	defer db.Close()
	client.IDs = db
	off := 0
	a.OfflineDays = &off
	events := make(chan mailsync.Event, 16)
	syncer := mailsync.New(mailsync.Options{Client: func() mc.Client { return client }, Cache: func() *mailcache.Cache { return db }, Config: mc.Config{Accounts: []account.Account{a}}, Events: func(e mailsync.Event) { events <- e }})
	defer syncer.Stop()
	syncer.StartAll()
	deadline := time.After(5 * time.Second)
	for _, cursor := range []string{"first", "second"} {
	wait:
		for {
			select {
			case event := <-events:
				switch e := event.(type) {
				case mailsync.FolderErrorEvent:
					t.Fatal(e.Err)
				case mailsync.FolderUpdateEvent:
					if len(e.Items) != 1 || e.Items[0].RemoteID != "abc" {
						t.Fatal(e.Items)
					}
					state, ok, err := db.State(t.Context(), a, "INBOX")
					if err != nil || !ok || state.Cursor != cursor {
						t.Fatal(state, err)
					}
					break wait
				}
			case <-deadline:
				t.Fatal("timed out waiting for provider sync")
			}
		}
		if cursor == "first" {
			syncer.Request(a.ID, "INBOX", mailsync.Request{Force: true})
		}
	}
}

func TestSharedLabelFlagsAndBodies(t *testing.T) {
	ctx := t.Context()
	var writes atomic.Int32
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/gmail/v1/users/me/messages/native/modify" || r.Method != "POST" {
			t.Error("unexpected mutation")
		}
		var data struct{ AddLabelIDs, RemoveLabelIDs []string }
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		switch writes.Add(1) {
		case 1:
			if strings.Join(data.AddLabelIDs, ",") != "STARRED" || len(data.RemoveLabelIDs) != 0 {
				t.Error("adding a star removed labels")
			}
		case 2:
			if strings.Join(data.RemoveLabelIDs, ",") != "UNREAD" {
				t.Error("unexpected read mutation")
			}
		case 3:
			if strings.Join(data.RemoveLabelIDs, ",") != "INBOX" {
				t.Error("wrong label removed")
			}
		}
	})
	db := openCache(t, t.TempDir())
	defer db.Close()
	client.IDs = db
	id, err := db.LocalID(ctx, a, "native")
	if err != nil {
		t.Fatal(err)
	}
	other := a
	other.ID = "two"
	if _, err = db.RemoteID(ctx, other, id); err == nil {
		t.Fatal("crossed accounts")
	}
	s := mail.Summary{UID: mail.LocalID(id), Validity: 1, RemoteID: "native", Labels: "INBOX Label_1", Subject: "Shared"}
	page := mailcache.Page{Items: []mail.Summary{s}, Validity: 1, Cursor: "1"}
	if err = db.StorePage(ctx, a, "INBOX", page, true); err != nil {
		t.Fatal(err)
	}
	if err = db.PutBody(ctx, a, "INBOX", s, []byte("Subject: Shared\r\n\r\nHello")); err != nil {
		t.Fatal(err)
	}
	if err = db.StorePage(ctx, a, "ALL", page, true); err != nil {
		t.Fatal(err)
	}
	all, err := db.LoadFolder(ctx, a, "ALL")
	if err != nil || len(all.Items) != 1 || !all.Items[0].Cached {
		t.Fatal("All Mail did not reuse cached Inbox body", err)
	}
	if msg, err := db.Message(ctx, a, "ALL", all.Items[0]); err != nil || msg.Body != "Hello" {
		t.Fatal("missing shared All Mail body", err)
	}
	if err = db.StorePage(ctx, a, "Label_1", page, true); err != nil {
		t.Fatal(err)
	}
	for _, op := range [][2]string{{mailcache.ActionAddLabel, "STARRED"}, {mailcache.ActionSeen, "true"}, {mailcache.ActionRemoveLabel, "INBOX"}} {
		if _, err = db.EnqueueOperation(ctx, a, "Label_1", s, op[0], op[1]); err != nil {
			t.Fatal(err)
		}
	}
	if writes.Load() != 0 {
		t.Fatal("network during offline update")
	}
	loaded, err := db.LoadFolder(ctx, a, "Label_1")
	if err != nil || len(loaded.Items) != 1 {
		t.Fatal(loaded, err)
	}
	hit := loaded.Items[0]
	if !hit.Seen || !hit.HasLabel("STARRED") || hit.HasLabel("INBOX") || !hit.Cached {
		t.Fatal(hit)
	}
	if msg, err := db.Message(ctx, a, "Label_1", hit); err != nil || msg.Body != "Hello" {
		t.Fatal("body not shared", err)
	}
	inbox, err := db.LoadFolder(ctx, a, "INBOX")
	if err != nil || len(inbox.Items) != 0 {
		t.Fatal(inbox, err)
	}
	service := operations.New(operations.Options{Client: func() mc.Client { return client }, Cache: func() *mailcache.Cache { return db }, Config: mc.Config{Accounts: []account.Account{a}}})
	service.Flush(ctx)
	if writes.Load() != 3 {
		t.Fatal("lost mutations", writes.Load())
	}
}

func TestProviderErrorDoesNotExposeDataOrAdvanceCursor(t *testing.T) {
	ctx := t.Context()
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/history" {
			fmt.Fprint(w, `{"historyId":"next","history":[{"messages":[{"id":"one"},{"id":"two"}]}]}`)
			return
		}
		http.Error(w, "private data", 403)
	})
	db := openCache(t, t.TempDir())
	defer db.Close()
	client.IDs = db
	if err := db.StorePage(ctx, a, "INBOX", mailcache.Page{Validity: 1, Cursor: "start"}, true); err != nil {
		t.Fatal(err)
	}
	state, ok, err := db.State(ctx, a, "INBOX")
	if err != nil || !ok {
		t.Fatal(state, err)
	}
	delta, err := client.Sync(ctx, a, "INBOX", state, 100)
	if err == nil || strings.Contains(err.Error(), "private") || delta.Cursor != "" || delta.Full {
		t.Fatal(delta, err)
	}
	if err = db.ApplySync(ctx, a, "INBOX", protocol.SyncChanges{Validity: 1, Cursor: "next", Added: []mail.Summary{{Validity: 2}}}); err == nil {
		t.Fatal("accepted invalid delta")
	}
	state, ok, err = db.State(ctx, a, "INBOX")
	if err != nil || !ok || state.Cursor != "start" {
		t.Fatal(state, err)
	}
}

func TestSendAndArchiveAreSeparate(t *testing.T) {
	var sends, copies int
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if !strings.HasPrefix(r.URL.Query().Get("q"), "rfc822msgid:") {
				t.Error("missing retry lookup")
			}
			fmt.Fprint(w, `{"messages":[{"id":"exists"}]}`)
			return
		}
		var data struct {
			ThreadID string
			Raw      string
			LabelIds []string
		}
		if json.NewDecoder(r.Body).Decode(&data) != nil {
			t.Error("invalid payload")
		}
		raw, err := base64.RawURLEncoding.DecodeString(data.Raw)
		if err != nil || !strings.Contains(string(raw), "Bcc: hidden@example.org") {
			t.Error("missing Bcc")
		}
		switch r.URL.Path {
		case "/gmail/v1/users/me/messages/send":
			if data.ThreadID != "same" {
				t.Error("lost native thread")
			}
			sends++
		case "/gmail/v1/users/me/messages":
			copies++
			if len(data.LabelIds) != 0 {
				t.Error("cannot assign SENT")
			}
		default:
			t.Error("unexpected route")
		}
	})
	ctx := t.Context()
	draft := mail.Draft{RemoteThread: "same", InReplyTo: "source@example.org", To: "someone@example.org", Bcc: "hidden@example.org", Body: "Synthetic"}
	sent, err := client.Send(ctx, a, a.DefaultSender(), draft)
	if err != nil || !sent.Accepted || len(sent.Raw) > 0 {
		t.Fatal(sent, err)
	}
	alias := account.Identity{AccountID: a.ID, ID: "alias"}
	raw := []byte("Message-ID: <copy@example.org>\r\nBcc: hidden@example.org\r\n\r\nSynthetic")
	if err = client.ArchiveSent(ctx, a, alias, raw); err != nil {
		t.Fatal(err)
	}
	if err = client.SaveSent(ctx, a, alias, raw); err != nil {
		t.Fatal(err)
	}
	if sends != 1 || copies != 1 {
		t.Fatal(sends, copies)
	}
}

func TestAccountHistoryProjectsLabelsAndReusesMetadata(t *testing.T) {
	ctx := t.Context()
	var reads, history, lists atomic.Int32
	client, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/") {
		case "labels":
			fmt.Fprint(w, `{"labels":[{"id":"INBOX","type":"system"}]}`)
		case "profile":
			fmt.Fprint(w, `{"emailAddress":"test@example.org","historyId":"1"}`)
		case "labels/INBOX":
			fmt.Fprint(w, `{"messagesUnread":5}`)
		case "messages":
			if q.Get("labelIds") == "UNREAD" {
				fmt.Fprint(w, "{}")
				return
			}
			lists.Add(1)
			if q.Get("labelIds") == "SENT" {
				fmt.Fprint(w, `{"messages":[{"id":"sent-elsewhere"}]}`)
				return
			}
			if q.Get("labelIds") == "INBOX" {
				fmt.Fprint(w, `{"messages":[{"id":"one"}],"nextPageToken":"inbox-next"}`)
			} else {
				fmt.Fprint(w, `{"messages":[{"id":"one"}],"nextPageToken":"all-next"}`)
			}
		case "messages/sent-elsewhere":
			fmt.Fprint(w, `{"id":"sent-elsewhere","labelIds":["SENT"],"payload":{"headers":[{"name":"Subject","value":"From another client"}]}}`)
		case "messages/one":
			if reads.Add(1) == 1 {
				fmt.Fprint(w, `{"id":"one","labelIds":["INBOX","Label_1"]}`)
			} else {
				fmt.Fprint(w, `{"id":"one","labelIds":["Label_2"]}`)
			}
		case "history":
			n := history.Add(1)
			if q.Get("startHistoryId") != fmt.Sprint(n) {
				t.Error("wrong account history", q)
			}
			if n == 3 {
				fmt.Fprint(w, `{"historyId":"4"}`)
			} else if n == 1 {
				fmt.Fprint(w, `{"historyId":"2"}`)
			} else {
				fmt.Fprint(w, `{"historyId":"3","history":[{"messages":[{"id":"one"}]}]}`)
			}
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	db := openCache(t, t.TempDir())
	defer db.Close()
	client.IDs = db
	off := 0
	a.OfflineDays = &off
	events := make(chan mailsync.Event, 16)
	worker := mailsync.New(mailsync.Options{Client: func() mc.Client { return client }, Cache: func() *mailcache.Cache { return db }, Config: mc.Config{Accounts: []account.Account{a}}, Events: func(e mailsync.Event) { events <- e }})
	defer worker.Stop()
	wait := func(folder string) {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case ev := <-events:
				switch e := ev.(type) {
				case mailsync.FolderErrorEvent:
					t.Fatal(e.Err)
				case mailsync.FolderUpdateEvent:
					if e.Folder == folder {
						return
					}
				}
			case <-timeout:
				t.Fatal("sync timeout", folder)
			}
		}
	}
	worker.StartAll()
	wait("INBOX")
	p, err := db.LoadFolder(ctx, a, "ALL")
	if err != nil || len(p.Items) != 1 {
		t.Fatal("missing local All Mail", p, err)
	}
	if err = db.PutBody(ctx, a, "INBOX", p.Items[0], []byte("Subject: Example\r\n\r\nUniqueBody")); err != nil {
		t.Fatal(err)
	}
	worker.Request(a.ID, "ALL", mailsync.Request{Force: true})
	wait("ALL")
	if reads.Load() != 1 {
		t.Fatal("duplicate metadata request", reads.Load())
	}
	worker.Request(a.ID, "INBOX", mailsync.Request{Force: true})
	wait("INBOX")
	if reads.Load() != 2 || lists.Load() != 2 {
		t.Fatal(reads.Load(), lists.Load())
	}
	for label, want := range map[string]int{"ALL": 1, "INBOX": 0, "Label_1": 0, "Label_2": 1} {
		hits, err := db.Search(ctx, a, label, "UniqueBody", 10)
		if err != nil || hits.Total != want || hits.Cached != want {
			t.Fatal(label, hits, err)
		}
		state, ok, err := db.State(ctx, a, label)
		if err != nil || !ok || state.Cursor != "3" || state.NextPage != map[string]string{"ALL": "all-next", "INBOX": "inbox-next"}[label] {
			t.Fatal(label, state, err)
		}
	}

	worker.Request(a.ID, "SENT", mailsync.Request{Force: true})
	wait("SENT")
	sent, err := db.LoadFolder(ctx, a, "SENT")
	if err != nil || len(sent.Items) != 1 || sent.Items[0].Subject != "From another client" {
		t.Fatal(sent, err)
	}
	all, err := db.LoadFolder(ctx, a, "ALL")
	if err != nil || len(all.Items) != 2 {
		t.Fatal(all, err)
	}
	inbox, err := db.LoadFolder(ctx, a, "INBOX")
	if err != nil || len(inbox.Items) != 0 {
		t.Fatal(inbox, err)
	}
}

func TestGmailUnreadCounts(t *testing.T) {
	c, a := mailbox(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/") {
		case "labels/INBOX":
			fmt.Fprint(w, `{"messagesUnread":142,"threadsUnread":10}`)
		case "labels/Label_2":
			fmt.Fprint(w, `{"messagesUnread":0}`)
		case "labels/Label_3":
			w.WriteHeader(404)
		case "messages":
			if q.Get("labelIds") != "UNREAD" || q.Get("includeSpamTrash") == "true" {
				t.Error(q)
			}
			if q.Get("pageToken") == "" {
				fmt.Fprint(w, `{"messages":[{"id":"a"}],"resultSizeEstimate":200,"nextPageToken":"two"}`)
			} else {
				fmt.Fprint(w, `{"messages":[{"id":"b"},{"id":"c"}]}`)
			}
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(500)
		}
	})
	counts := c.Backend(a).(protocol.UnreadSession).UnreadCounts(t.Context(), []string{"INBOX", "ALL", "Label_2", "Label_3"})
	_, zero := counts["Label_2"]
	if counts["INBOX"] != 142 || counts["ALL"] != 3 || !zero || len(counts) != 3 {
		t.Fatal(counts)
	}
}
