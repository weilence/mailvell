package app

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailsync"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

type syncEnv struct {
	srv  *imapmock.Server
	app  *app
	tt   *ui.Tester
	ac   mc.Account
	disk *mailcache.Cache
}

func mockPolicy() mailsync.Policy {
	return mailsync.Policy{
		InboxIdleSafety: time.Minute,
		InboxPoll:       time.Minute,
		SelectedFolder:  time.Minute,
		OtherFolder:     time.Minute,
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

func newSyncEnv(t *testing.T, caps []string, noModSeq, prefetch bool, msgs map[string][]imapmock.Message, policy mailsync.Policy) *syncEnv {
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
	a.syncs.SetPolicyOverride(&policy)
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

func countCommands(srv *imapmock.Server, prefix string, contains ...string) int {
	prefix = strings.ToUpper(prefix)
	n := 0
	for _, cmd := range srv.Commands() {
		upper := strings.ToUpper(strings.TrimSpace(cmd))
		if !strings.HasPrefix(upper, prefix) {
			continue
		}
		ok := true
		for _, part := range contains {
			if !strings.Contains(upper, strings.ToUpper(part)) {
				ok = false
				break
			}
		}
		if ok {
			n++
		}
	}
	return n
}

func waitUILimit(t *testing.T, tt *ui.Tester, what string, limit time.Duration, cond func() bool) {
	t.Helper()
	until := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(until) {
			t.Fatal(what, tt.Texts())
		}
		runtime.Gosched()
		tt.Frame()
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
		b := env.app.Box.Peek()
		if b.Folder != step.folder || !env.tt.HasText(step.subject) {
			t.Fatalf("cached folder switch to %s did not render immediately: folder=%s texts=%v", step.folder, b.Folder, env.tt.Texts())
		}
	}
	assertNoCommands(t, env.srv, "LOGIN", "LIST", "EXAMINE", "SELECT", "UID FETCH", "UID SEARCH", "FETCH ")
	if b := env.app.Box.Peek(); b.Folder != "Archive" {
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
		if cached == nil || env.app.Box.Peek().Folder != "Archive" {
			return false
		}
		for _, s := range cached.Items {
			if s.Subject == "Inbox pushed" {
				return env.srv.IdleCount() > 0
			}
		}
		return false
	})
	if env.app.Box.Peek().Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("background INBOX sync changed the selected view: %+v", env.app.Box.Peek())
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
		b := env.app.Box.Peek()
		return len(b.Items) == 2 && env.tt.HasText("Project") && env.tt.HasText("Second")
	})
	// Populate and keep a fresh cached Archive page for the cancellation test.
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive cached", func() bool {
		b := env.app.Box.Peek()
		return b.Folder == "Archive" && len(b.Items) == 1 && env.tt.HasText("Archive one")
	})
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "back to cached inbox", func() bool {
		return env.app.Box.Peek().Folder == "INBOX" && env.tt.HasText("Project")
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
		return env.app.QueuePending.Peek() == 1 && !env.app.Locked.Peek()
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if env.app.Box.Peek().Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("navigation did not immediately show cached Archive: %+v", env.app.Box.Peek())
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
		return serverSeen && cachedSeen && fresh && env.app.QueuePending.Peek() == 0 &&
			env.app.Box.Peek().Folder == "Archive"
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
	policy.SelectedFolder = 150 * time.Millisecond
	policy.InboxPoll = 150 * time.Millisecond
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
		b := env.app.Box.Peek()
		return env.app.SyncFailed.Peek() && strings.Contains(env.app.Status.Peek(), "同步失败") &&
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
		b := env.app.Box.Peek()
		if len(b.Items) != 2 || b.Items[0].Subject != "After reconnect" || b.Items[1].Subject != "Before" {
			return false
		}
		return !env.app.SyncFailed.Peek() && env.app.Status.Peek() == "同步完成" &&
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
		b := env.app.Box.Peek()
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
		b := env.app.Box.Peek()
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
		b := env.app.Box.Peek()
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
		return len(env.app.Box.Peek().Items) == 2 && env.tt.HasText("One") && env.tt.HasText("Two")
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
		b := env.app.Box.Peek()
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
	policy.SelectedFolder = 90 * time.Millisecond
	policy.InboxPoll = 90 * time.Millisecond
	policy.FolderListFresh = time.Hour
	policy.IdleWait = time.Minute
	env := newSyncEnv(t,
		[]string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": {mockMessage("Before poll", "Before body")}},
		policy)
	waitUI(t, env.tt, "initial fallback sync", func() bool {
		return env.app.Status.Peek() == "同步完成" && env.tt.HasText("Before poll")
	})
	env.srv.ResetCommands()
	env.srv.Append("INBOX", mockMessage("After poll", "After body"))
	// No manual refresh and no IDLE capability: the per-folder freshness
	// timer must poll without refreshing unrelated folder-list metadata.
	waitUI(t, env.tt, "polling fallback discovers new mail", func() bool {
		b := env.app.Box.Peek()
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
		b := env.app.Box.Peek()
		return len(b.Items) == 2 && b.Items[0].Subject == "New" &&
			env.app.Status.Peek() == "同步完成" && env.srv.IdleCount() > 0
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
		b := env.app.Box.Peek()
		return len(b.Items) == 100 && b.More && b.Items[0].UID == 150 && env.tt.HasText("Mail 150")
	})
	if _, ok := env.tt.Find("加载更早邮件"); ok {
		t.Fatal("an idle list must not show a permanent load-more button")
	}
	env.tt.Scroll(ui.Point{X: 360, Y: 400}, 0, 10000)
	waitUI(t, env.tt, "older page loaded", func() bool {
		b := env.app.Box.Peek()
		return len(b.Items) == 150 && !b.More && b.Items[149].UID == 1 &&
			env.app.Status.Peek() == "同步完成"
	})
	page, err := env.disk.Load(t.Context(), env.ac, "INBOX", 0, 200)
	if err != nil || len(page.Items) != 150 || page.More {
		t.Fatalf("older page not cached: %d more=%v err=%v", len(page.Items), page.More, err)
	}
	checkClean(t, env.tt)

	// A fresh worker has no in-memory page count when its first sync finishes.
	env.app.stopSync()
	env.app.stopQueue()
	restarted := newApp(env.app.store, *env.app.Config.Peek())
	restarted.client.Roots = env.app.client.Roots
	restarted.disk = env.disk
	restarted.restoreFolders()
	tt := ui.NewTester(restarted.start, 1200, 750)
	defer tt.Close()
	defer restarted.stopQueue()
	defer restarted.stopSync()
	waitUI(t, tt, "initial sync preserves older pages after restart", func() bool {
		b := restarted.Box.Peek()
		return restarted.Status.Peek() == "同步完成" && len(b.Items) == 150 && !b.More && b.Items[149].UID == 1
	})
	checkClean(t, tt)
}

func TestOtherFolderStatusProbeFlagsValidityAndFailureFallback(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.OtherFolder = 120 * time.Millisecond
	policy.InboxPoll = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	policy.IdleWait = 5 * time.Second
	archiveSeen := mockMessage("Archive seen", "Seen body")
	archiveSeen.Flags = []string{`\Seen`}
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Inbox", "Inbox body")},
			"Archive": {archiveSeen, mockMessage("Archive unseen", "Unseen body")},
			"Notes":   {mockMessage("Notes", "Notes body")},
		},
		policy)
	waitUI(t, env.tt, "initial inbox", func() bool {
		return env.tt.HasText("Inbox") && env.tt.HasText("同步完成")
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive cached", func() bool {
		return env.app.Box.Peek().Folder == "Archive" && len(env.app.Box.Peek().Items) == 2
	})
	if err := env.tt.Click("Notes"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "notes cached", func() bool {
		b := env.app.Box.Peek()
		return b.Folder == "Notes" && len(b.Items) == 1 && b.Items[0].Subject == "Notes"
	})
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "inbox selected", func() bool {
		return env.app.Box.Peek().Folder == "INBOX" && env.app.Box.Peek().Account.ID == env.ac.ID
	})
	env.srv.ResetCommands()
	waitUI(t, env.tt, "low-frequency STATUS checks", func() bool {
		return countCommands(env.srv, "STATUS", "ARCHIVE") >= 1 &&
			countCommands(env.srv, "STATUS", "NOTES") >= 1
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != 0 || countCommands(env.srv, "EXAMINE", "NOTES") != 0 {
		t.Fatalf("unchanged other folders were opened instead of skipped by STATUS: %v", env.srv.Commands())
	}
	// Swap read/unread flags without changing the unseen count. Only the
	// reliable HIGHESTMODSEQ change proves a refresh is needed.
	env.srv.SetSeen("Archive", 1, false)
	env.srv.SetSeen("Archive", 2, true)
	waitUI(t, env.tt, "same-count flag swap synced", func() bool {
		page, err := env.disk.Load(t.Context(), env.ac, "Archive", 0, 10)
		if err != nil || len(page.Items) != 2 {
			return false
		}
		seen := map[uint32]bool{}
		for _, item := range page.Items {
			seen[uint32(item.UID)] = item.Seen
		}
		return !seen[1] && seen[2]
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") == 0 ||
		countCommands(env.srv, "UID FETCH", "CHANGEDSINCE") == 0 {
		t.Fatalf("flag change did not use incremental EXAMINE/CHANGEDSINCE: %v", env.srv.Commands())
	}
	// UIDVALIDITY changes are a replacement, not a delta.
	env.srv.SetValidity("Notes", 9999)
	env.srv.Update("Notes", 1, func(m *imapmock.Message) { m.Subject = "Notes replaced" })
	waitUI(t, env.tt, "UIDVALIDITY replacement synced", func() bool {
		state, ok, err := env.disk.State(t.Context(), env.ac, "Notes")
		if err != nil || !ok || state.Validity != 9999 {
			return false
		}
		page, err := env.disk.Load(t.Context(), env.ac, "Notes", 0, 10)
		return err == nil && len(page.Items) == 1 && page.Items[0].Subject == "Notes replaced"
	})
	if countCommands(env.srv, "EXAMINE", "NOTES") == 0 {
		t.Fatalf("UIDVALIDITY change did not trigger EXAMINE: %v", env.srv.Commands())
	}
	// A failed STATUS must never be treated as unchanged; fall back once to
	// EXAMINE and then resume cheap STATUS probes.
	examsBefore := countCommands(env.srv, "EXAMINE", "ARCHIVE") + countCommands(env.srv, "EXAMINE", "NOTES")
	statusBefore := countCommands(env.srv, "STATUS")
	env.srv.FailNext("STATUS", 1)
	waitUI(t, env.tt, "STATUS failure falls back to EXAMINE", func() bool {
		return countCommands(env.srv, "EXAMINE", "ARCHIVE")+countCommands(env.srv, "EXAMINE", "NOTES") > examsBefore
	})
	deadline := time.Now().Add(320 * time.Millisecond)
	for time.Now().Before(deadline) {
		runtime.Gosched()
		env.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	examsAfter := countCommands(env.srv, "EXAMINE", "ARCHIVE") + countCommands(env.srv, "EXAMINE", "NOTES")
	if examsAfter != examsBefore+1 {
		t.Fatalf("STATUS failure did not fall back exactly once: before=%d after=%d commands=%v", examsBefore, examsAfter, env.srv.Commands())
	}
	if countCommands(env.srv, "STATUS") <= statusBefore {
		t.Fatalf("cheap STATUS probes did not resume after fallback: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestStatusFallbackWithoutReliableModSeq(t *testing.T) {
	for _, tc := range []struct {
		name     string
		caps     []string
		noModSeq bool
	}{
		{name: "no CONDSTORE", caps: []string{"IMAP4rev1"}},
		{name: "NOMODSEQ", caps: []string{"IMAP4rev1", "CONDSTORE"}, noModSeq: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := mockPolicy()
			policy.SelectedFolder = 5 * time.Second
			policy.OtherFolder = 130 * time.Millisecond
			policy.InboxPoll = 5 * time.Second
			policy.InboxIdleSafety = 5 * time.Second
			policy.FolderListFresh = 10 * time.Second
			env := newSyncEnv(t, tc.caps, tc.noModSeq, false,
				map[string][]imapmock.Message{
					"INBOX":   {mockMessage("Inbox", "Inbox body")},
					"Archive": {mockMessage("Archive", "Archive body")},
				}, policy)
			waitUI(t, env.tt, "initial inbox", func() bool {
				return env.tt.HasText("Inbox") && env.tt.HasText("同步完成")
			})
			if err := env.tt.Click("归档"); err != nil {
				t.Fatal(err, env.tt.Texts())
			}
			waitUI(t, env.tt, "archive cached", func() bool {
				b := env.app.Box.Peek()
				return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
			})
			if err := env.tt.Click("收件箱"); err != nil {
				t.Fatal(err, env.tt.Texts())
			}
			waitUI(t, env.tt, "inbox selected", func() bool {
				return env.app.Box.Peek().Folder == "INBOX"
			})
			env.srv.ResetCommands()
			waitUI(t, env.tt, "reliable full flag reconciliation at low frequency", func() bool {
				return countCommands(env.srv, "EXAMINE", "ARCHIVE") >= 2
			})
			if countCommands(env.srv, "STATUS") != 0 {
				t.Fatalf("STATUS was trusted without a reliable modseq baseline: %v", env.srv.Commands())
			}
			for _, cmd := range env.srv.Commands() {
				if strings.Contains(strings.ToUpper(cmd), "CHANGEDSINCE") {
					t.Fatalf("fallback used CHANGEDSINCE: %q", cmd)
				}
			}
			checkClean(t, env.tt)
		})
	}
}

func TestSelectedFolderHighFrequencyAndDowngrade(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 120 * time.Millisecond
	policy.OtherFolder = 700 * time.Millisecond
	policy.InboxPoll = 700 * time.Millisecond
	policy.InboxIdleSafety = 700 * time.Millisecond
	policy.FolderListFresh = 10 * time.Second
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Inbox", "Inbox body")},
			"Archive": {mockMessage("Archive", "Archive body")},
			"Notes":   {mockMessage("Notes", "Notes body")},
		}, policy)
	waitUI(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for _, folder := range []string{"Archive", "Notes"} {
		label := folder
		if folder == "Archive" {
			label = "归档"
		}
		if err := env.tt.Click(label); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		waitUI(t, env.tt, "cache "+folder, func() bool {
			return env.app.Box.Peek().Folder == folder && len(env.app.Box.Peek().Items) == 1
		})
	}
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive selected", func() bool { return env.app.Box.Peek().Folder == "Archive" })
	env.srv.ResetCommands()
	waitUI(t, env.tt, "selected folder high-frequency checks", func() bool {
		return countCommands(env.srv, "EXAMINE", "ARCHIVE") >= 2
	})
	if countCommands(env.srv, "EXAMINE", "NOTES") != 0 || countCommands(env.srv, "EXAMINE", "INBOX") != 0 ||
		countCommands(env.srv, "STATUS", "NOTES") != 0 || countCommands(env.srv, "STATUS", "INBOX") != 0 {
		t.Fatalf("other folders were checked at selected-folder frequency: %v", env.srv.Commands())
	}
	// Leaving Archive downgrades it immediately to the low-frequency role.
	notesExams := countCommands(env.srv, "EXAMINE", "NOTES")
	if err := env.tt.Click("Notes"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	archiveExamsAtSwitch := countCommands(env.srv, "EXAMINE", "ARCHIVE")
	waitUI(t, env.tt, "new selected folder high frequency", func() bool {
		return countCommands(env.srv, "EXAMINE", "NOTES") >= notesExams+2
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != archiveExamsAtSwitch {
		t.Fatalf("Archive was still checked at selected-folder frequency after leaving: %v", env.srv.Commands())
	}
	waitUI(t, env.tt, "former selected folder uses low-frequency STATUS", func() bool {
		return countCommands(env.srv, "STATUS", "ARCHIVE") >= 1
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != archiveExamsAtSwitch {
		t.Fatalf("unchanged former selected folder was opened instead of STATUS: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestIdleInboxSafetyCheckAndImmediateEvent(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 3 * time.Second
	policy.InboxIdleSafety = 1200 * time.Millisecond
	policy.InboxPoll = 100 * time.Millisecond
	policy.OtherFolder = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	policy.IdleWait = 2 * time.Second
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Initial", "Initial body")},
			"Archive": {mockMessage("Archive", "Archive body")},
		}, policy)
	waitUI(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Initial") })
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive selected", func() bool {
		b := env.app.Box.Peek()
		return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
	})
	waitUI(t, env.tt, "IDLE on inbox", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.ResetCommands()
	env.srv.Append("INBOX", mockMessage("Safety check", "Safety body"))
	deadline := time.Now().Add(280 * time.Millisecond)
	for time.Now().Before(deadline) {
		runtime.Gosched()
		env.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	inboxKey := [2]string{env.ac.ID, "INBOX"}
	if cached := env.app.cache[inboxKey]; cached != nil {
		for _, item := range cached.Items {
			if item.Subject == "Safety check" {
				t.Fatal("INBOX was synced before the IDLE safety-check interval")
			}
		}
	}
	if countCommands(env.srv, "EXAMINE", "INBOX") != 0 {
		t.Fatalf("INBOX safe-check interval was not respected: %v", env.srv.Commands())
	}
	waitUILimit(t, env.tt, "IDLE safety check finds server change", 3*time.Second, func() bool {
		cached := env.app.cache[inboxKey]
		if cached == nil || env.srv.IdleCount() == 0 {
			return false
		}
		for _, item := range cached.Items {
			if item.Subject == "Safety check" {
				return true
			}
		}
		return false
	})
	if countCommands(env.srv, "EXAMINE", "INBOX") == 0 {
		t.Fatalf("safety check did not EXAMINE INBOX: %v", env.srv.Commands())
	}
	// An IDLE event refreshes immediately, well before the next safety check.
	env.srv.ResetCommands()
	env.srv.Append("INBOX", mockMessage("Pushed", "Pushed body"))
	env.srv.PushExists("INBOX")
	waitUILimit(t, env.tt, "IDLE event triggers immediate sync", 800*time.Millisecond, func() bool {
		cached := env.app.cache[inboxKey]
		if cached == nil || env.srv.IdleCount() == 0 {
			return false
		}
		for _, item := range cached.Items {
			if item.Subject == "Pushed" {
				return true
			}
		}
		return false
	})
	if env.srv.CommandCount("LIST") != 0 || env.srv.CommandCount("LOGIN") != 0 {
		t.Fatalf("IDLE event caused redundant LIST/LOGIN: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestNoIdleInboxUsesConfiguredFallbackPoll(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.InboxPoll = 130 * time.Millisecond
	policy.OtherFolder = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Inbox", "Inbox body")},
			"Archive": {mockMessage("Archive", "Archive body")},
		}, policy)
	waitUI(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	waitUI(t, env.tt, "archive selected", func() bool {
		b := env.app.Box.Peek()
		return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
	})
	env.srv.ResetCommands()
	env.srv.Append("INBOX", mockMessage("Polled", "Polled body"))
	inboxKey := [2]string{env.ac.ID, "INBOX"}
	waitUILimit(t, env.tt, "no-IDLE inbox fallback poll", time.Second, func() bool {
		cached := env.app.cache[inboxKey]
		if cached == nil {
			return false
		}
		for _, item := range cached.Items {
			if item.Subject == "Polled" {
				return true
			}
		}
		return false
	})
	if countCommands(env.srv, "EXAMINE", "INBOX") == 0 || env.srv.CommandCount("IDLE") != 0 {
		t.Fatalf("fallback poll did not use EXAMINE without IDLE: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestFolderListStatusCombinesProbes(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.OtherFolder = 350 * time.Millisecond
	policy.FolderListFresh = 150 * time.Millisecond
	policy.InboxPoll = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.IdleWait = 5 * time.Second
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "LIST-STATUS"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {mockMessage("Inbox", "Inbox body")},
			"Archive": {mockMessage("Archive", "Archive body")},
			"Notes":   {mockMessage("Notes", "Notes body")},
		}, policy)
	waitUI(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for _, folder := range []string{"Archive", "Notes", "INBOX"} {
		label := folder
		if folder == "Archive" {
			label = "归档"
		} else if folder == "INBOX" {
			label = "收件箱"
		}
		if err := env.tt.Click(label); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		waitUI(t, env.tt, "selected and cached "+folder, func() bool {
			b := env.app.Box.Peek()
			return b.Folder == folder && len(b.Items) == 1 && env.app.Status.Peek() == "同步完成"
		})
	}
	env.srv.ResetCommands()
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		runtime.Gosched()
		env.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if countCommands(env.srv, "LIST", "RETURN", "STATUS") == 0 {
		t.Fatalf("LIST-STATUS was not used: %v", env.srv.Commands())
	}
	if countCommands(env.srv, "STATUS") != 0 {
		t.Fatalf("separate STATUS commands were issued despite combined LIST-STATUS: %v", env.srv.Commands())
	}
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != 0 || countCommands(env.srv, "EXAMINE", "NOTES") != 0 {
		t.Fatalf("unchanged other folders were opened despite combined status: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}

func TestManyOpenedFoldersBoundedLowFrequencyProbes(t *testing.T) {
	messages := map[string][]imapmock.Message{
		"INBOX": {mockMessage("Inbox", "Inbox body")},
	}
	for i := 1; i <= 15; i++ {
		name := fmt.Sprintf("F%02d", i)
		messages[name] = []imapmock.Message{mockMessage("Mail "+name, "Body "+name)}
	}
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.OtherFolder = 200 * time.Millisecond
	policy.InboxPoll = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	env := newSyncEnv(t, []string{"IMAP4rev1", "CONDSTORE"}, false, false, messages, policy)
	waitUI(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for i := 1; i <= 15; i++ {
		name := fmt.Sprintf("F%02d", i)
		if i == 14 {
			env.tt.Scroll(ui.Point{X: 100, Y: 400}, 0, 180)
			env.tt.Frame()
		}
		if err := env.tt.Click(name); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		waitUI(t, env.tt, "cached "+name, func() bool {
			return env.app.Box.Peek().Folder == name && env.tt.HasText("Mail "+name)
		})
	}
	env.app.open(env.ac, "INBOX")
	waitUI(t, env.tt, "inbox selected after sweep", func() bool { return env.app.Box.Peek().Folder == "INBOX" })
	env.srv.ResetCommands()
	unique := func() int {
		n := 0
		for i := 1; i <= 15; i++ {
			if countCommands(env.srv, "STATUS", fmt.Sprintf("F%02d", i)) > 0 {
				n++
			}
		}
		return n
	}
	waitUI(t, env.tt, "bounded low-frequency folder probes", func() bool {
		return unique() >= mailsync.MaxTrackedFolders-1
	})
	if got := unique(); got > mailsync.MaxTrackedFolders-1 {
		t.Fatalf("all opened folders stayed in the background set: %d unique STATUS folders", got)
	}
	if total := countCommands(env.srv, "STATUS"); total > 3*(mailsync.MaxTrackedFolders-1) {
		t.Fatalf("opening many folders produced a probe storm: %d STATUS commands", total)
	}
	for i := 1; i <= 15; i++ {
		name := fmt.Sprintf("F%02d", i)
		if countCommands(env.srv, "EXAMINE", name) != 0 {
			t.Fatalf("unchanged folder %s was opened by background probing: %v", name, env.srv.Commands())
		}
	}
	checkClean(t, env.tt)
}

func TestPrefetchYieldsToManualRefreshWithoutReconnect(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, true,
		map[string][]imapmock.Message{"INBOX": {
			mockMessage("Prefetch one", "Body one"),
			mockMessage("Prefetch two", "Body two"),
			mockMessage("Prefetch three", "Body three"),
		}},
		mockPolicy())
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.srv.SetHook(func(rest string) error {
		upper := strings.ToUpper(rest)
		if strings.HasPrefix(upper, "UID FETCH") && strings.Contains(upper, "BODY.PEEK") {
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
	waitUI(t, env.tt, "sync and prefetch starts", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	env.srv.Append("INBOX", mockMessage("Manual priority", "Manual body"))
	before := len(env.srv.Commands())
	if err := env.tt.Click("刷新"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	env.srv.SetHook(nil)
	close(release)
	waitUILimit(t, env.tt, "manual refresh runs before remaining prefetch", 2*time.Second, func() bool {
		b := env.app.Box.Peek()
		if len(b.Items) != 4 || b.Items[0].Subject != "Manual priority" {
			return false
		}
		commands := env.srv.Commands()[before:]
		bodyIndex := -1
		examIndex := -1
		for i, cmd := range commands {
			upper := strings.ToUpper(cmd)
			if examIndex < 0 && strings.HasPrefix(upper, "EXAMINE") && strings.Contains(upper, "INBOX") {
				examIndex = i
			}
			if examIndex >= 0 && strings.HasPrefix(upper, "UID FETCH") && strings.Contains(upper, "BODY.PEEK") {
				bodyIndex = i
				break
			}
		}
		return examIndex >= 0 && bodyIndex > examIndex
	})
	// Remaining body work resumes on the same session after the manual pass.
	waitUI(t, env.tt, "prefetch resumes and caches all bodies", func() bool {
		page, err := env.disk.Load(t.Context(), env.ac, "INBOX", 0, 10)
		if err != nil || len(page.Items) != 4 {
			return false
		}
		for _, item := range page.Items {
			if !item.Cached {
				return false
			}
		}
		return true
	})
	if env.srv.CommandCount("LOGIN") != 1 {
		t.Fatalf("prefetch yield/restart opened another connection: %v", env.srv.Commands())
	}
	checkClean(t, env.tt)
}
