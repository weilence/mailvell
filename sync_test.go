package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/imapmock"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

type syncEnv struct {
	srv  *imapmock.Server
	app  *app
	tt   *ui.Tester
	ac   mc.Account
	disk *mailcache.Cache
}

func mockPolicy() syncPolicy {
	return syncPolicy{
		FolderFresh:     time.Minute,
		FolderListFresh: time.Hour,
		JobTimeout:      5 * time.Second,
		BackoffBase:     40 * time.Millisecond,
		BackoffMax:      240 * time.Millisecond,
		IdleWait:        time.Minute,
	}
}

func mockRaw(subject, body string) []byte {
	return []byte("From: sender@example.org\r\nTo: user@example.org\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body)
}

func mockMessage(subject, body string) imapmock.Message {
	return imapmock.Message{
		Subject: subject, From: "sender@example.org", To: "user@example.org",
		Date: time.Now(), Raw: mockRaw(subject, body),
	}
}

func newSyncEnv(t *testing.T, caps []string, noModSeq, prefetch bool, msgs map[string][]imapmock.Message, policy syncPolicy) *syncEnv {
	t.Helper()
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	srv, err := imapmock.Start(imapmock.Options{
		TLSConfig: &tls.Config{Certificates: cert.TLS.Certificates},
		Caps:      caps, NoModSeq: noModSeq,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	host, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	for folder, list := range msgs {
		srv.CreateFolder(folder)
		for _, msg := range list {
			srv.Append(folder, msg)
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	days := 0
	if prefetch {
		days = 90
	}
	ac := mc.Account{
		ID: "local", Name: "Mock", Email: "user@example.org",
		Incoming:    mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing:    mc.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"},
		OfflineDays: &days,
	}
	disk, err := mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, mc.Config{Accounts: []mc.Account{ac}})
	a.client.Roots = roots
	a.disk = disk
	a.syncs.policy = policy
	tt := ui.NewTester(a.start, 1200, 750)
	t.Cleanup(func() {
		a.stopSync()
		a.stopPrefetch()
		a.stopQueue()
		a.cancelCacheUsageReads()
		disk.Close()
		tt.Close()
	})
	return &syncEnv{srv: srv, app: a, tt: tt, ac: ac, disk: disk}
}

func assertNoCommands(t *testing.T, srv *imapmock.Server, prefixes ...string) {
	t.Helper()
	for _, cmd := range srv.Commands() {
		upper := strings.ToUpper(strings.TrimSpace(cmd))
		for _, prefix := range prefixes {
			if strings.HasPrefix(upper, strings.ToUpper(prefix)) {
				t.Fatalf("unexpected IMAP command %q (%s)", cmd, prefix)
			}
		}
	}
}

func TestRapidFolderSwitchReusesCacheAndSession(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, true,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Inbox one", "Inbox body")},
			"Archive": {mockMessage("Archive one", "Archive body")},
		},
		mockPolicy())
	env.tt.SetSystemMenus(true)
	waitUI(t, env.tt, "initial inbox sync and preview", func() bool {
		return env.tt.HasText("Inbox one") && env.tt.HasText("Inbox body") &&
			env.tt.HasText("已加载 1 封    ·    可离线阅读 1 封")
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive sync and preview", func() bool {
		return env.tt.HasText("Archive one") && env.tt.HasText("Archive body") &&
			env.tt.HasText("已加载 1 封    ·    可离线阅读 1 封")
	})
	waitUI(t, env.tt, "background IDLE on inbox", func() bool { return env.srv.IdleCount() > 0 })
	if logins := env.srv.CommandCount("LOGIN"); logins != 1 {
		t.Fatalf("folder sync and prefetch opened %d logins, want one shared session: %v", logins, env.srv.Commands())
	}
	if lists := env.srv.CommandCount("LIST"); lists != 1 {
		t.Fatalf("folder list refreshed %d times before navigation test: %v", lists, env.srv.Commands())
	}

	env.srv.ResetCommands()
	for _, step := range []struct {
		label, folder, subject string
	}{
		{"收件箱", "INBOX", "Inbox one"},
		{"归档", "Archive", "Archive one"},
		{"收件箱", "INBOX", "Inbox one"},
		{"归档", "Archive", "Archive one"},
		{"归档", "Archive", "Archive one"},
		{"收件箱", "INBOX", "Inbox one"},
		{"归档", "Archive", "Archive one"},
	} {
		if err := env.tt.Click(step.label); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		b := env.app.box.Peek()
		if b.Folder != step.folder || !env.tt.HasText(step.subject) {
			t.Fatalf("cached folder switch to %s did not render immediately: folder=%s texts=%v", step.folder, b.Folder, env.tt.Texts())
		}
	}
	assertNoCommands(t, env.srv, "LOGIN", "LIST", "EXAMINE", "SELECT", "UID FETCH", "UID SEARCH", "FETCH ")
	if b := env.app.box.Peek(); b.Folder != "Archive" {
		t.Fatalf("rapid switches ended on %s", b.Folder)
	}

	// IDLE belongs to the background worker's INBOX watch, not the selected
	// Archive view. A push updates the cached INBOX while Archive stays open.
	waitUI(t, env.tt, "IDLE re-established", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.Append("INBOX", mockMessage("Inbox pushed", "Pushed body"))
	env.srv.PushExists("INBOX")
	inboxKey := [2]string{env.ac.ID, "INBOX"}
	waitUI(t, env.tt, "background push updates cached inbox", func() bool {
		cached := env.app.cache[inboxKey]
		if cached == nil || env.app.box.Peek().Folder != "Archive" {
			return false
		}
		for _, s := range cached.Items {
			if s.Subject == "Inbox pushed" {
				return env.srv.IdleCount() > 0
			}
		}
		return false
	})
	if env.app.box.Peek().Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("background INBOX sync changed the selected view: %+v", env.app.box.Peek())
	}
	if env.srv.CommandCount("LIST") != 0 || env.srv.CommandCount("LOGIN") != 0 {
		t.Fatalf("IDLE push caused LIST or LOGIN: %v", env.srv.Commands())
	}
	env.srv.ResetCommands()
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if !env.tt.HasText("Inbox pushed") || !env.tt.HasText("Inbox one") {
		t.Fatalf("fresh pushed inbox was not shown from cache: %v", env.tt.Texts())
	}
	assertNoCommands(t, env.srv, "LOGIN", "LIST", "EXAMINE", "SELECT", "UID FETCH", "UID SEARCH", "FETCH ")
	checkClean(t, env.tt)
}

func TestSyncNavigationDoesNotCancelAndReappliesQueue(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX": {
				mockMessage("Project", "Project body"),
				mockMessage("Second", "Second body"),
			},
			"Archive": {mockMessage("Archive one", "Archive body")},
		},
		mockPolicy())
	env.tt.SetSystemMenus(true)
	waitUI(t, env.tt, "initial inbox", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && env.tt.HasText("Project") && env.tt.HasText("Second")
	})
	// Populate and keep a fresh cached Archive page for the cancellation test.
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive cached", func() bool {
		b := env.app.box.Peek()
		return b.Folder == "Archive" && len(b.Items) == 1 && env.tt.HasText("Archive one")
	})
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "back to cached inbox", func() bool {
		return env.app.box.Peek().Folder == "INBOX" && env.tt.HasText("Project")
	})
	waitUI(t, env.tt, "IDLE before manual refresh", func() bool { return env.srv.IdleCount() > 0 })

	env.srv.Append("INBOX", mockMessage("Server fresh", "Fresh body"))
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.srv.SetHook(func(rest string) error {
		if strings.HasPrefix(strings.ToUpper(rest), "UID FETCH") {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		return nil
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	env.srv.ResetCommands()
	if err := env.tt.Click("刷新"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "refresh blocked in CONDSTORE fetch", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	beforeSwitch := len(env.srv.Commands())
	// Queue an optimistic seen flag while the sync pass holds queueMu. The
	// background pass must not be cancelled by navigation or overwrite intent.
	projectRect, ok := env.tt.Find("Project")
	if !ok {
		t.Fatal(env.tt.Texts())
	}
	env.tt.RightClickAt(projectRect.Center())
	if err := env.tt.ChooseMenuItem("标为已读"); err != nil {
		t.Fatal(err, env.tt.Menu())
	}
	waitUI(t, env.tt, "seen intent queued", func() bool {
		return env.app.queuePending.Peek() == 1 && !env.app.locked.Peek()
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if env.app.box.Peek().Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("navigation did not immediately show cached Archive: %+v", env.app.box.Peek())
	}
	for _, cmd := range env.srv.Commands()[beforeSwitch:] {
		if strings.Contains(strings.ToUpper(cmd), "ARCHIVE") || strings.HasPrefix(strings.ToUpper(cmd), "LOGIN") {
			t.Fatalf("navigation issued a sync/login while another refresh was active: %q", cmd)
		}
	}
	env.srv.SetHook(nil)
	close(release)

	waitUI(t, env.tt, "incremental result, queue replay, and cache", func() bool {
		msgs := env.srv.Messages("INBOX")
		serverSeen := false
		for _, msg := range msgs {
			if msg.Subject == "Project" {
				for _, f := range msg.Flags {
					if strings.EqualFold(f, `\Seen`) {
						serverSeen = true
					}
				}
			}
		}
		page, err := env.disk.Load(t.Context(), env.ac, "INBOX", 0, 10)
		if err != nil || len(page.Items) != 3 {
			return false
		}
		cachedSeen := false
		fresh := false
		for _, s := range page.Items {
			if s.Subject == "Project" && s.Seen {
				cachedSeen = true
			}
			if s.Subject == "Server fresh" {
				fresh = true
			}
		}
		return serverSeen && cachedSeen && fresh && env.app.queuePending.Peek() == 0 &&
			env.app.box.Peek().Folder == "Archive"
	})
	if !env.tt.HasText("Archive one") || env.tt.HasText("Server fresh") {
		t.Fatalf("stale INBOX refresh replaced the selected Archive view: %v", env.tt.Texts())
	}
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if !env.tt.HasText("Server fresh") || !env.tt.HasText("Project") {
		t.Fatalf("cached INBOX did not merge delta and queued seen intent: %v", env.tt.Texts())
	}
	if err := env.tt.Click("Project"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if !env.tt.HasText("标为未读") {
		t.Fatalf("queued seen flag was not preserved after refresh: %v", env.tt.Texts())
	}
	checkClean(t, env.tt)
}

func TestSyncServerFailureBackoffAndReconnect(t *testing.T) {
	policy := mockPolicy()
	policy.FolderFresh = 150 * time.Millisecond
	policy.FolderListFresh = time.Second
	policy.IdleWait = 100 * time.Millisecond
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {mockMessage("Before", "Before body")}},
		policy)
	waitUI(t, env.tt, "initial sync", func() bool {
		return env.tt.HasText("Before") && env.tt.HasText("同步完成")
	})
	waitUI(t, env.tt, "initial IDLE", func() bool { return env.srv.IdleCount() > 0 })
	initialLogins := env.srv.CommandCount("LOGIN")
	initialAccepted := env.srv.Accepted()

	env.srv.SetAvailable(false)
	waitUI(t, env.tt, "failure keeps cache and reports backoff", func() bool {
		b := env.app.box.Peek()
		return env.app.syncFailed.Peek() && strings.Contains(env.app.status.Peek(), "同步失败") &&
			len(b.Items) == 1 && env.tt.HasText("Before")
	})
	// While unavailable the worker keeps backing off instead of spinning on
	// reconnect attempts, and the cached list remains visible.
	time.Sleep(120 * time.Millisecond)
	attempts := env.srv.Accepted() - initialAccepted
	if attempts < 2 || attempts > 10 {
		t.Fatalf("unexpected reconnect attempt count during backoff: %d", attempts)
	}
	env.srv.Append("INBOX", mockMessage("After reconnect", "Recovered body"))
	env.srv.SetAvailable(true)
	waitUI(t, env.tt, "worker reconnects and syncs", func() bool {
		b := env.app.box.Peek()
		if len(b.Items) != 2 || b.Items[0].Subject != "After reconnect" || b.Items[1].Subject != "Before" {
			return false
		}
		return !env.app.syncFailed.Peek() && env.app.status.Peek() == "同步完成" &&
			env.srv.IdleCount() > 0
	})
	if env.srv.Accepted() <= initialAccepted || env.srv.CommandCount("LOGIN") <= initialLogins {
		t.Fatalf("worker did not establish a new session: accepted=%d logins=%d", env.srv.Accepted(), env.srv.CommandCount("LOGIN"))
	}
	waitUI(t, env.tt, "recovered preview", func() bool { return env.tt.HasText("After reconnect") })
	checkClean(t, env.tt)
}

func TestCondStoreUIDValidityThroughUI(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {
			mockMessage("One", "One body"),
			mockMessage("Two", "Two body"),
		}},
		mockPolicy())
	waitUI(t, env.tt, "initial sync", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && env.tt.HasText("One") && env.tt.HasText("Two")
	})
	env.srv.SetSeen("INBOX", 1, true)
	env.srv.Expunge("INBOX", 2)
	env.srv.Append("INBOX", mockMessage("Fresh", "Fresh body"))
	env.srv.ResetCommands()
	if err := env.tt.Click("刷新"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "CONDSTORE delta in UI", func() bool {
		b := env.app.box.Peek()
		if len(b.Items) != 2 || b.Items[0].Subject != "Fresh" || b.Items[1].Subject != "One" || !b.Items[1].Seen {
			return false
		}
		for _, s := range b.Items {
			if s.Subject == "Two" {
				return false
			}
		}
		return env.tt.HasText("Fresh") && env.tt.HasText("One") && !env.tt.HasText("Two")
	})
	state, ok, err := env.disk.State(t.Context(), env.ac, "INBOX")
	if err != nil || !ok || state.Validity == 0 || state.UIDNext != 4 || state.HighestModSeq == 0 ||
		len(state.UIDs) != 2 || state.UIDs[0] != 1 || state.UIDs[1] != 3 {
		t.Fatalf("persisted delta baseline: %+v ok=%v err=%v", state, ok, err)
	}
	joined := strings.ToUpper(strings.Join(env.srv.Commands(), "\n"))
	if !strings.Contains(joined, "CHANGEDSINCE") || !strings.Contains(joined, "UID SEARCH") {
		t.Fatalf("UI refresh did not use CONDSTORE plus UID reconciliation: %v", env.srv.Commands())
	}
	if logins := env.srv.CommandCount("LOGIN"); logins != 0 {
		t.Fatalf("manual refresh opened %d new logins, want reused session", logins)
	}

	// UIDVALIDITY replacement uses one EXAMINE and consumes the full page from
	// the same selection; it must not merge the previous UID generation.
	env.srv.SetValidity("INBOX", 7777)
	env.srv.Update("INBOX", 1, func(m *imapmock.Message) { m.Subject = "After validity" })
	env.srv.ResetCommands()
	if err := env.tt.Click("刷新"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "UIDVALIDITY full replacement in UI", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && b.Items[0].Subject == "Fresh" &&
			b.Items[1].Subject == "After validity" && env.tt.HasText("After validity")
	})
	state, ok, err = env.disk.State(t.Context(), env.ac, "INBOX")
	if err != nil || !ok || state.Validity != 7777 || len(state.UIDs) != 2 {
		t.Fatalf("UIDVALIDITY replacement baseline: %+v ok=%v err=%v", state, ok, err)
	}
	commands := strings.ToUpper(strings.Join(env.srv.Commands(), "\n"))
	if strings.Contains(commands, "CHANGEDSINCE") {
		t.Fatalf("UIDVALIDITY replacement reused stale delta: %v", env.srv.Commands())
	}
	if examines := env.srv.CommandCount("EXAMINE"); examines != 1 {
		t.Fatalf("replacement page repeated EXAMINE %d times: %v", examines, env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestNOModSeqFallbackThroughUI(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, true, false,
		map[string][]imapmock.Message{"INBOX": {
			mockMessage("One", "One body"),
			mockMessage("Two", "Two body"),
		}},
		mockPolicy())
	waitUI(t, env.tt, "initial fallback sync", func() bool {
		return len(env.app.box.Peek().Items) == 2 && env.tt.HasText("One") && env.tt.HasText("Two")
	})
	state, ok, err := env.disk.State(t.Context(), env.ac, "INBOX")
	if err != nil || !ok || state.HighestModSeq != 0 {
		t.Fatalf("NOMODSEQ baseline was not degraded to zero: %+v ok=%v err=%v", state, ok, err)
	}
	env.srv.SetSeen("INBOX", 1, true)
	env.srv.Expunge("INBOX", 2)
	env.srv.Append("INBOX", mockMessage("Fresh", "Fresh body"))
	env.srv.ResetCommands()
	if err := env.tt.Click("刷新"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "NOMODSEQ full flag reconciliation", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && b.Items[0].Subject == "Fresh" && b.Items[1].Subject == "One" && b.Items[1].Seen
	})
	state, ok, err = env.disk.State(t.Context(), env.ac, "INBOX")
	if err != nil || !ok || state.HighestModSeq != 0 || len(state.UIDs) != 2 {
		t.Fatalf("NOMODSEQ fallback state: %+v ok=%v err=%v", state, ok, err)
	}
	commands := strings.ToUpper(strings.Join(env.srv.Commands(), "\n"))
	if strings.Contains(commands, "CHANGEDSINCE") {
		t.Fatalf("NOMODSEQ path used CHANGEDSINCE: %v", env.srv.Commands())
	}
	if !strings.Contains(commands, "EXAMINE") || !strings.Contains(commands, "UID SEARCH") {
		t.Fatalf("fallback did not reconcile UIDs: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestPollingFallbackWithoutIdle(t *testing.T) {
	policy := mockPolicy()
	policy.FolderFresh = 90 * time.Millisecond
	policy.FolderListFresh = time.Hour
	policy.IdleWait = time.Minute
	env := newSyncEnv(t,
		[]string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": {mockMessage("Before poll", "Before body")}},
		policy)
	waitUI(t, env.tt, "initial fallback sync", func() bool {
		return env.app.status.Peek() == "同步完成" && env.tt.HasText("Before poll")
	})
	env.srv.ResetCommands()
	env.srv.Append("INBOX", mockMessage("After poll", "After body"))
	// No manual refresh and no IDLE capability: the per-folder freshness
	// timer must poll without refreshing unrelated folder-list metadata.
	waitUI(t, env.tt, "polling fallback discovers new mail", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && b.Items[0].Subject == "After poll" && env.tt.HasText("After poll")
	})
	for _, cmd := range env.srv.Commands() {
		upper := strings.ToUpper(cmd)
		if upper == "IDLE" || strings.Contains(upper, "CHANGEDSINCE") {
			t.Fatalf("unsupported server was sent IDLE/CONDSTORE command: %q", cmd)
		}
	}
	if env.srv.CommandCount("LIST") != 0 {
		t.Fatalf("message poll redundantly refreshed folder metadata: %v", env.srv.Commands())
	}
	if env.srv.CommandCount("EXAMINE") == 0 {
		t.Fatalf("poll did not read the mailbox: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestFolderRefreshCoalescesWhileInFlight(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {mockMessage("One", "One body")}},
		mockPolicy())
	waitUI(t, env.tt, "initial sync", func() bool {
		return env.tt.HasText("One") && env.tt.HasText("同步完成")
	})
	waitUI(t, env.tt, "IDLE before manual refreshes", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.Append("INBOX", mockMessage("New", "New body"))
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.srv.SetHook(func(rest string) error {
		if strings.HasPrefix(strings.ToUpper(rest), "UID FETCH") {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		return nil
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	env.srv.ResetCommands()
	for i := 0; i < 4; i++ {
		if err := env.tt.Click("刷新"); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		if i == 0 {
			waitUI(t, env.tt, "first refresh blocked", func() bool {
				select {
				case <-entered:
					return true
				default:
					return false
				}
			})
		}
	}
	env.srv.SetHook(nil)
	close(release)
	waitUI(t, env.tt, "new message and coalesced follow-up", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 2 && b.Items[0].Subject == "New" &&
			env.app.status.Peek() == "同步完成" && env.srv.IdleCount() > 0
	})
	// The in-flight pass plus at most one trailing forced pass. Four rapid
	// refresh clicks must not queue four separate network passes.
	if examines := env.srv.CommandCount("EXAMINE"); examines > 2 {
		t.Fatalf("rapid refreshes were not coalesced: %d EXAMINE commands: %v", examines, env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestLoadMorePagesThroughBackgroundWorker(t *testing.T) {
	messages := make([]imapmock.Message, 0, 150)
	for i := 1; i <= 150; i++ {
		subject := fmt.Sprintf("Mail %03d", i)
		messages = append(messages, imapmock.Message{
			Subject: subject, From: "sender@example.org",
			To: "user@example.org", Date: time.Now(), Raw: mockRaw(subject, "Body"),
		})
	}
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{"INBOX": messages},
		mockPolicy())
	waitUI(t, env.tt, "first page", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 100 && b.More && b.Items[0].UID == 150 && env.tt.HasText("Mail 150")
	})
	if err := env.tt.Click("加载更早邮件"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "older page loaded", func() bool {
		b := env.app.box.Peek()
		return len(b.Items) == 150 && !b.More && b.Items[149].UID == 1 &&
			env.app.status.Peek() == "同步完成"
	})
	page, err := env.disk.Load(t.Context(), env.ac, "INBOX", 0, 200)
	if err != nil || len(page.Items) != 150 || page.More {
		t.Fatalf("older page not cached: %d more=%v err=%v", len(page.Items), page.More, err)
	}
	checkClean(t, env.tt)
}
