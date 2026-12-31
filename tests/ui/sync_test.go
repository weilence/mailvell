package ui_test

import (
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/app"
	mailsync "github.com/weilence/mailvell/internal/mail/sync"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

type syncEnv struct {
	srv  *imapmock.Server
	app  *app.Headless
	opts app.HeadlessOptions
	tt   *ui.Tester
	ac   account.Account
	disk *storage.Cache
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

func newSyncEnv(t *testing.T, caps []string, noModSeq, prefetch bool, msgs map[string][]imapmock.Message, policy mailsync.Policy) *syncEnv {
	t.Helper()
	return newSyncEnvWithOptions(t, imapmock.Options{Caps: caps, NoModSeq: noModSeq}, prefetch, msgs, policy)
}
func newSyncEnvWithOptions(t *testing.T, options imapmock.Options, prefetch bool, msgs map[string][]imapmock.Message, policy mailsync.Policy) *syncEnv {
	t.Helper()
	srv, roots := imapmock.Scripted(t, options)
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
	days := 0
	if prefetch {
		days = 90
	}
	ac := account.Account{
		ID: "local", Name: "Mock", Email: "user@example.org",
		Incoming:    account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing:    account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user", Security: "TLS"},
		OfflineDays: &days,
	}
	disk, err := storage.Open(t.TempDir(), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	opts := app.HeadlessOptions{Store: mc.Store{Secrets: testutil.Secrets{account.AccountSecret(ac.ID): "test"}}, Config: mc.Config{Accounts: []account.Account{ac}}, Cache: disk, Roots: roots, Policy: &policy}
	a := app.NewHeadless(opts)
	tt := ui.NewTester(a.Start, 1200, 750)
	env := &syncEnv{srv: srv, app: a, tt: tt, ac: ac, disk: disk, opts: opts}
	t.Cleanup(func() {
		defer env.tt.Close()
		env.app.Close()
		if err := disk.Close(); err != nil {
			t.Error(err)
		}
		uitest.CheckClean(t, env.tt)
	})
	return env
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

func TestRapidFolderSwitchReusesCacheAndSession(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, true,
		map[string][]imapmock.Message{
			"INBOX":   {imapmock.NewMessage("Inbox one", "Inbox body")},
			"Archive": {imapmock.NewMessage("Archive one", "Archive body")},
		},
		mockPolicy())
	env.tt.SetSystemMenus(true)
	uitest.Wait(t, env.tt, "initial inbox sync and preview", func() bool {
		return env.tt.HasText("Inbox one") && env.tt.HasText("Inbox body") &&
			len(env.app.Snapshot().Box.Items) == 1 && env.app.Snapshot().Box.Items[0].Cached
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive sync and preview", func() bool {
		return env.tt.HasText("Archive one") && env.tt.HasText("Archive body") &&
			len(env.app.Snapshot().Box.Items) == 1 && env.app.Snapshot().Box.Items[0].Cached
	})
	uitest.Wait(t, env.tt, "background IDLE on inbox", func() bool { return env.srv.IdleCount() > 0 })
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
		b := env.app.Snapshot().Box
		if b.Folder != step.folder || !env.tt.HasText(step.subject) {
			t.Fatalf("cached folder switch to %s did not render immediately: folder=%s texts=%v", step.folder, b.Folder, env.tt.Texts())
		}
	}
	assertNoCommands(t, env.srv, "LOGIN", "LIST", "EXAMINE", "SELECT", "UID FETCH", "UID SEARCH", "FETCH ")
	if b := env.app.Snapshot().Box; b.Folder != "Archive" {
		t.Fatalf("rapid switches ended on %s", b.Folder)
	}

	// IDLE belongs to the background worker's INBOX watch, not the selected
	// Archive view. A push updates the cached INBOX while Archive stays open.
	uitest.Wait(t, env.tt, "IDLE re-established", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.Append("INBOX", imapmock.NewMessage("Inbox pushed", "Pushed body"))
	env.srv.PushExists("INBOX")

	uitest.Wait(t, env.tt, "background push updates cached inbox", func() bool {
		cached := env.app.CachedItems(env.ac.ID, "INBOX")
		if cached == nil || env.app.Snapshot().Box.Folder != "Archive" {
			return false
		}
		for _, s := range cached {
			if s.Subject == "Inbox pushed" {
				return env.srv.IdleCount() > 0
			}
		}
		return false
	})
	if env.app.Snapshot().Box.Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("background INBOX sync changed the selected view: %+v", env.app.Snapshot().Box)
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
	uitest.CheckClean(t, env.tt)
}

func TestSyncNavigationDoesNotCancelAndReappliesQueue(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX": {
				imapmock.NewMessage("Project", "Project body"),
				imapmock.NewMessage("Second", "Second body"),
			},
			"Archive": {imapmock.NewMessage("Archive one", "Archive body")},
		},
		mockPolicy())
	env.tt.SetSystemMenus(true)
	uitest.Wait(t, env.tt, "initial inbox", func() bool {
		b := env.app.Snapshot().Box
		return len(b.Items) == 2 && env.tt.HasText("Project") && env.tt.HasText("Second")
	})
	// Populate and keep a fresh cached Archive page for the cancellation test.
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive cached", func() bool {
		b := env.app.Snapshot().Box
		return b.Folder == "Archive" && len(b.Items) == 1 && env.tt.HasText("Archive one")
	})
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "back to cached inbox", func() bool {
		return env.app.Snapshot().Box.Folder == "INBOX" && env.tt.HasText("Project")
	})
	uitest.Wait(t, env.tt, "IDLE before manual refresh", func() bool { return env.srv.IdleCount() > 0 })

	env.srv.Append("INBOX", imapmock.NewMessage("Server fresh", "Fresh body"))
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
	env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	uitest.Wait(t, env.tt, "refresh blocked in CONDSTORE fetch", func() bool {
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
	uitest.Wait(t, env.tt, "seen intent queued", func() bool {
		frame := env.app.Snapshot()
		return frame.QueuePending == 1 && !frame.Locked
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	if env.app.Snapshot().Box.Folder != "Archive" || !env.tt.HasText("Archive one") {
		t.Fatalf("navigation did not immediately show cached Archive: %+v", env.app.Snapshot().Box)
	}
	for _, cmd := range env.srv.Commands()[beforeSwitch:] {
		if strings.Contains(strings.ToUpper(cmd), "ARCHIVE") || strings.HasPrefix(strings.ToUpper(cmd), "LOGIN") {
			t.Fatalf("navigation issued a sync/login while another refresh was active: %q", cmd)
		}
	}
	env.srv.SetHook(nil)
	close(release)

	uitest.Wait(t, env.tt, "incremental result, queue replay, and cache", func() bool {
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
		return serverSeen && cachedSeen && fresh && env.app.Snapshot().QueuePending == 0 &&
			env.app.Snapshot().Box.Folder == "Archive"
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
	uitest.CheckClean(t, env.tt)
}

func TestSyncServerFailureBackoffAndReconnect(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 150 * time.Millisecond
	policy.InboxPoll = 150 * time.Millisecond
	policy.FolderListFresh = time.Second
	policy.IdleWait = 100 * time.Millisecond
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {imapmock.NewMessage("Before", "Before body")}},
		policy)
	uitest.Wait(t, env.tt, "initial sync", func() bool {
		return env.tt.HasText("Before") && env.app.Snapshot().Status == "同步完成"
	})
	uitest.Wait(t, env.tt, "initial IDLE", func() bool { return env.srv.IdleCount() > 0 })
	initialLogins := env.srv.CommandCount("LOGIN")
	initialAccepted := env.srv.Accepted()

	env.srv.SetAvailable(false)
	uitest.Wait(t, env.tt, "failure keeps cache and reports backoff", func() bool {
		b := env.app.Snapshot().Box
		frame := env.app.Snapshot()
		return frame.SyncFailed && strings.Contains(frame.Status, "同步失败") &&
			len(b.Items) == 1 && env.tt.HasText("Before")
	})
	// While unavailable the worker keeps backing off instead of spinning on
	// reconnect attempts, and the cached list remains visible.
	time.Sleep(120 * time.Millisecond)
	// A busy host may schedule the second dial after the observation window.
	// Still require a retry and enforce the upper bound on the entire interval.
	uitest.WaitLimit(t, env.tt, "second reconnect attempt", 4*policy.BackoffMax, func() bool {
		return env.srv.Accepted()-initialAccepted >= 2
	})
	attempts := env.srv.Accepted() - initialAccepted
	if attempts < 2 || attempts > 10 {
		t.Fatalf("unexpected reconnect attempt count during backoff: %d", attempts)
	}
	env.srv.Append("INBOX", imapmock.NewMessage("After reconnect", "Recovered body"))
	env.srv.SetAvailable(true)
	uitest.Wait(t, env.tt, "worker reconnects and syncs", func() bool {
		b := env.app.Snapshot().Box
		if len(b.Items) != 2 || b.Items[0].Subject != "After reconnect" || b.Items[1].Subject != "Before" {
			return false
		}
		frame := env.app.Snapshot()
		return !frame.SyncFailed && frame.Status == "同步完成" &&
			env.srv.IdleCount() > 0
	})
	if env.srv.Accepted() <= initialAccepted || env.srv.CommandCount("LOGIN") <= initialLogins {
		t.Fatalf("worker did not establish a new session: accepted=%d logins=%d", env.srv.Accepted(), env.srv.CommandCount("LOGIN"))
	}
	uitest.Wait(t, env.tt, "recovered preview", func() bool { return env.tt.HasText("After reconnect") })
	uitest.CheckClean(t, env.tt)
}

func TestCondStoreUIDValidityThroughUI(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {
			imapmock.NewMessage("One", "One body"),
			imapmock.NewMessage("Two", "Two body"),
		}},
		mockPolicy())
	uitest.Wait(t, env.tt, "initial sync", func() bool {
		b := env.app.Snapshot().Box
		return len(b.Items) == 2 && env.tt.HasText("One") && env.tt.HasText("Two")
	})
	env.srv.SetSeen("INBOX", 1, true)
	env.srv.Expunge("INBOX", 2)
	env.srv.Append("INBOX", imapmock.NewMessage("Fresh", "Fresh body"))
	env.srv.ResetCommands()
	env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	uitest.Wait(t, env.tt, "CONDSTORE delta in UI", func() bool {
		b := env.app.Snapshot().Box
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
	env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	uitest.Wait(t, env.tt, "UIDVALIDITY full replacement in UI", func() bool {
		b := env.app.Snapshot().Box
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
	uitest.CheckClean(t, env.tt)
}

func TestNOModSeqFallbackThroughUI(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, true, false,
		map[string][]imapmock.Message{"INBOX": {
			imapmock.NewMessage("One", "One body"),
			imapmock.NewMessage("Two", "Two body"),
		}},
		mockPolicy())
	uitest.Wait(t, env.tt, "initial fallback sync", func() bool {
		return len(env.app.Snapshot().Box.Items) == 2 && env.tt.HasText("One") && env.tt.HasText("Two")
	})
	state, ok, err := env.disk.State(t.Context(), env.ac, "INBOX")
	if err != nil || !ok || state.HighestModSeq != 0 {
		t.Fatalf("NOMODSEQ baseline was not degraded to zero: %+v ok=%v err=%v", state, ok, err)
	}
	env.srv.SetSeen("INBOX", 1, true)
	env.srv.Expunge("INBOX", 2)
	env.srv.Append("INBOX", imapmock.NewMessage("Fresh", "Fresh body"))
	env.srv.ResetCommands()
	env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	uitest.Wait(t, env.tt, "NOMODSEQ full flag reconciliation", func() bool {
		b := env.app.Snapshot().Box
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
	uitest.CheckClean(t, env.tt)
}

func TestPollingFallbackWithoutIdle(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 90 * time.Millisecond
	policy.InboxPoll = 90 * time.Millisecond
	policy.FolderListFresh = time.Hour
	policy.IdleWait = time.Minute
	env := newSyncEnv(t,
		[]string{"IMAP4rev1"}, false, false,
		map[string][]imapmock.Message{"INBOX": {imapmock.NewMessage("Before poll", "Before body")}},
		policy)
	uitest.Wait(t, env.tt, "initial fallback sync", func() bool {
		return env.app.Snapshot().Status == "同步完成" && env.tt.HasText("Before poll")
	})
	env.srv.ResetCommands()
	env.srv.Append("INBOX", imapmock.NewMessage("After poll", "After body"))
	// No manual refresh and no IDLE capability: the per-folder freshness
	// timer must poll without refreshing unrelated folder-list metadata.
	uitest.Wait(t, env.tt, "polling fallback discovers new mail", func() bool {
		b := env.app.Snapshot().Box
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
	uitest.CheckClean(t, env.tt)
}

func TestFolderRefreshCoalescesWhileInFlight(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE", "IDLE"}, false, false,
		map[string][]imapmock.Message{"INBOX": {imapmock.NewMessage("One", "One body")}},
		mockPolicy())
	uitest.Wait(t, env.tt, "initial sync", func() bool {
		return env.tt.HasText("One") && env.app.Snapshot().Status == "同步完成"
	})
	uitest.Wait(t, env.tt, "IDLE before manual refreshes", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.Append("INBOX", imapmock.NewMessage("New", "New body"))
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
	list, ok := env.tt.Find("邮件列表")
	if !ok || env.tt.HasText("正在刷新邮件…") {
		t.Fatal(env.tt.Texts())
	}
	env.tt.Scroll(list.Center(), 0, -40)
	uitest.Wait(t, env.tt, "first refresh blocked", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	env.tt.Advance(200 * time.Millisecond)
	spinner, ok := env.tt.AccessByRole(ui.RoleProgress, "正在刷新邮件…")
	newList, _ := env.tt.Find("邮件列表")
	if !ok || newList.Y <= list.Y || !env.tt.HasText("One") {
		t.Fatal("refresh should push existing rows below the progress indicator", env.tt.Texts(), spinner)
	}
	for range 3 {
		env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	}
	env.srv.SetHook(nil)
	close(release)
	uitest.Wait(t, env.tt, "new message and coalesced follow-up", func() bool {
		b := env.app.Snapshot().Box
		return len(b.Items) == 2 && b.Items[0].Subject == "New" &&
			env.app.Snapshot().Status == "同步完成" && env.srv.IdleCount() > 0 && !env.tt.HasText("正在刷新邮件…")
	})
	env.tt.Advance(time.Second)
	if restored, _ := env.tt.Find("邮件列表"); restored != list {
		t.Fatal("list did not return after refresh", list, restored)
	}
	// The in-flight pass plus at most one trailing forced pass. Four rapid
	// refresh clicks must not queue four separate network passes.
	if examines := env.srv.CommandCount("EXAMINE"); examines > 2 {
		t.Fatalf("rapid refreshes were not coalesced: %d EXAMINE commands: %v", examines, env.srv.Commands())
	}
	uitest.CheckClean(t, env.tt)
}

func TestLoadMorePagesThroughBackgroundWorker(t *testing.T) {
	messages := make([]imapmock.Message, 0, 150)
	for i := 1; i <= 150; i++ {
		subject := fmt.Sprintf("Mail %03d", i)
		messages = append(messages, imapmock.Message{
			Subject: subject, From: "sender@example.org",
			To: "user@example.org", Date: time.Now(), Raw: imapmock.RawMessage(subject, "Body"),
		})
	}
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{"INBOX": messages},
		mockPolicy())
	uitest.Wait(t, env.tt, "first page", func() bool {
		b := env.app.Snapshot().Box
		return len(b.Items) == 100 && b.More && b.Items[0].UID == 150 && env.tt.HasText("Mail 150")
	})
	if _, ok := env.tt.Find("加载更早邮件"); ok {
		t.Fatal("an idle list must not show a permanent load-more button")
	}
	env.tt.Scroll(ui.Point{X: 360, Y: 400}, 0, 10000)
	uitest.Wait(t, env.tt, "older page loaded", func() bool {
		b := env.app.Snapshot().Box
		return len(b.Items) == 150 && !b.More && b.Items[149].UID == 1 &&
			env.app.Snapshot().Status == "同步完成"
	})
	page, err := env.disk.Load(t.Context(), env.ac, "INBOX", 0, 200)
	if err != nil || len(page.Items) != 150 || page.More {
		t.Fatalf("older page not cached: %d more=%v err=%v", len(page.Items), page.More, err)
	}
	uitest.CheckClean(t, env.tt)

	// A fresh worker has no in-memory page count when its first sync finishes.
	env.app.Close()
	env.tt.Close()
	env.opts.Policy = nil
	restarted := app.NewHeadless(env.opts)
	tt := ui.NewTester(restarted.Start, 1200, 750)
	env.app, env.tt = restarted, tt
	uitest.Wait(t, tt, "initial sync preserves older pages after restart", func() bool {
		b := restarted.Snapshot().Box
		return restarted.Snapshot().Status == "同步完成" && len(b.Items) == 150 && !b.More && b.Items[149].UID == 1
	})
	uitest.CheckClean(t, tt)
}

func TestOtherFolderStatusProbeFlagsValidityAndFailureFallback(t *testing.T) {
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.OtherFolder = 120 * time.Millisecond
	policy.InboxPoll = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	policy.IdleWait = 5 * time.Second
	archiveSeen := imapmock.NewMessage("Archive seen", "Seen body")
	archiveSeen.Flags = []string{`\Seen`}
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, false,
		map[string][]imapmock.Message{
			"INBOX":   {imapmock.NewMessage("Inbox", "Inbox body")},
			"Archive": {archiveSeen, imapmock.NewMessage("Archive unseen", "Unseen body")},
			"Notes":   {imapmock.NewMessage("Notes", "Notes body")},
		},
		policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool {
		return env.tt.HasText("Inbox") && env.app.Snapshot().Status == "同步完成"
	})
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive cached", func() bool {
		frame := env.app.Snapshot()
		return frame.Box.Folder == "Archive" && len(frame.Box.Items) == 2
	})
	if err := env.tt.Click("Notes"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "notes cached", func() bool {
		b := env.app.Snapshot().Box
		return b.Folder == "Notes" && len(b.Items) == 1 && b.Items[0].Subject == "Notes"
	})
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "inbox selected", func() bool {
		frame := env.app.Snapshot()
		return frame.Box.Folder == "INBOX" && frame.Box.Account.ID == env.ac.ID
	})
	env.srv.ResetCommands()
	uitest.Wait(t, env.tt, "low-frequency STATUS checks", func() bool {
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
	uitest.Wait(t, env.tt, "same-count flag swap synced", func() bool {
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
	uitest.Wait(t, env.tt, "UIDVALIDITY replacement synced", func() bool {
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
	uitest.Wait(t, env.tt, "STATUS failure falls back to EXAMINE", func() bool {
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
	uitest.CheckClean(t, env.tt)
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
					"INBOX":   {imapmock.NewMessage("Inbox", "Inbox body")},
					"Archive": {imapmock.NewMessage("Archive", "Archive body")},
				}, policy)
			uitest.Wait(t, env.tt, "initial inbox", func() bool {
				return env.tt.HasText("Inbox") && env.app.Snapshot().Status == "同步完成"
			})
			if err := env.tt.Click("归档"); err != nil {
				t.Fatal(err, env.tt.Texts())
			}
			uitest.Wait(t, env.tt, "archive cached", func() bool {
				b := env.app.Snapshot().Box
				return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
			})
			if err := env.tt.Click("收件箱"); err != nil {
				t.Fatal(err, env.tt.Texts())
			}
			uitest.Wait(t, env.tt, "inbox selected", func() bool {
				return env.app.Snapshot().Box.Folder == "INBOX"
			})
			env.srv.ResetCommands()
			uitest.Wait(t, env.tt, "reliable full flag reconciliation at low frequency", func() bool {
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
			uitest.CheckClean(t, env.tt)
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
			"INBOX":   {imapmock.NewMessage("Inbox", "Inbox body")},
			"Archive": {imapmock.NewMessage("Archive", "Archive body")},
			"Notes":   {imapmock.NewMessage("Notes", "Notes body")},
		}, policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for _, folder := range []string{"Archive", "Notes"} {
		label := folder
		if folder == "Archive" {
			label = "归档"
		}
		if err := env.tt.Click(label); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		uitest.Wait(t, env.tt, "cache "+folder, func() bool {
			frame := env.app.Snapshot()
			return frame.Box.Folder == folder && len(frame.Box.Items) == 1
		})
	}
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive selected", func() bool { return env.app.Snapshot().Box.Folder == "Archive" })
	env.srv.ResetCommands()
	uitest.Wait(t, env.tt, "selected folder high-frequency checks", func() bool {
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
	uitest.Wait(t, env.tt, "new selected folder high frequency", func() bool {
		return countCommands(env.srv, "EXAMINE", "NOTES") >= notesExams+2
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != archiveExamsAtSwitch {
		t.Fatalf("Archive was still checked at selected-folder frequency after leaving: %v", env.srv.Commands())
	}
	uitest.Wait(t, env.tt, "former selected folder uses low-frequency STATUS", func() bool {
		return countCommands(env.srv, "STATUS", "ARCHIVE") >= 1
	})
	if countCommands(env.srv, "EXAMINE", "ARCHIVE") != archiveExamsAtSwitch {
		t.Fatalf("unchanged former selected folder was opened instead of STATUS: %v", env.srv.Commands())
	}
	uitest.CheckClean(t, env.tt)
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
			"INBOX":   {imapmock.NewMessage("Initial", "Initial body")},
			"Archive": {imapmock.NewMessage("Archive", "Archive body")},
		}, policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Initial") })
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive selected", func() bool {
		b := env.app.Snapshot().Box
		return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
	})
	uitest.Wait(t, env.tt, "IDLE on inbox", func() bool { return env.srv.IdleCount() > 0 })
	env.srv.ResetCommands()
	env.srv.Append("INBOX", imapmock.NewMessage("Safety check", "Safety body"))
	deadline := time.Now().Add(280 * time.Millisecond)
	for time.Now().Before(deadline) {
		runtime.Gosched()
		env.tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}

	if cached := env.app.CachedItems(env.ac.ID, "INBOX"); cached != nil {
		for _, item := range cached {
			if item.Subject == "Safety check" {
				t.Fatal("INBOX was synced before the IDLE safety-check interval")
			}
		}
	}
	if countCommands(env.srv, "EXAMINE", "INBOX") != 0 {
		t.Fatalf("INBOX safe-check interval was not respected: %v", env.srv.Commands())
	}
	uitest.WaitLimit(t, env.tt, "IDLE safety check finds server change", 3*time.Second, func() bool {
		cached := env.app.CachedItems(env.ac.ID, "INBOX")
		if cached == nil || env.srv.IdleCount() == 0 {
			return false
		}
		for _, item := range cached {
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
	env.srv.Append("INBOX", imapmock.NewMessage("Pushed", "Pushed body"))
	env.srv.PushExists("INBOX")
	uitest.WaitLimit(t, env.tt, "IDLE event triggers immediate sync", 800*time.Millisecond, func() bool {
		cached := env.app.CachedItems(env.ac.ID, "INBOX")
		if cached == nil || env.srv.IdleCount() == 0 {
			return false
		}
		for _, item := range cached {
			if item.Subject == "Pushed" {
				return true
			}
		}
		return false
	})
	if env.srv.CommandCount("LIST") != 0 || env.srv.CommandCount("LOGIN") != 0 {
		t.Fatalf("IDLE event caused redundant LIST/LOGIN: %v", env.srv.Commands())
	}
	uitest.CheckClean(t, env.tt)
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
			"INBOX":   {imapmock.NewMessage("Inbox", "Inbox body")},
			"Archive": {imapmock.NewMessage("Archive", "Archive body")},
		}, policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	if err := env.tt.Click("归档"); err != nil {
		t.Fatal(err, env.tt.Texts())
	}
	uitest.Wait(t, env.tt, "archive selected", func() bool {
		b := env.app.Snapshot().Box
		return b.Folder == "Archive" && len(b.Items) == 1 && b.Items[0].Subject == "Archive"
	})
	env.srv.ResetCommands()
	env.srv.Append("INBOX", imapmock.NewMessage("Polled", "Polled body"))

	uitest.WaitLimit(t, env.tt, "no-IDLE inbox fallback poll", time.Second, func() bool {
		cached := env.app.CachedItems(env.ac.ID, "INBOX")
		if cached == nil {
			return false
		}
		for _, item := range cached {
			if item.Subject == "Polled" {
				return true
			}
		}
		return false
	})
	if countCommands(env.srv, "EXAMINE", "INBOX") == 0 || env.srv.CommandCount("IDLE") != 0 {
		t.Fatalf("fallback poll did not use EXAMINE without IDLE: %v", env.srv.Commands())
	}
	uitest.CheckClean(t, env.tt)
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
			"INBOX":   {imapmock.NewMessage("Inbox", "Inbox body")},
			"Archive": {imapmock.NewMessage("Archive", "Archive body")},
			"Notes":   {imapmock.NewMessage("Notes", "Notes body")},
		}, policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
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
		uitest.Wait(t, env.tt, "selected and cached "+folder, func() bool {
			b := env.app.Snapshot().Box
			return b.Folder == folder && len(b.Items) == 1 && env.app.Snapshot().Status == "同步完成"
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
	uitest.CheckClean(t, env.tt)
}

func TestManyOpenedFoldersBoundedLowFrequencyProbes(t *testing.T) {
	messages := map[string][]imapmock.Message{
		"INBOX": {imapmock.NewMessage("Inbox", "Inbox body")},
	}
	for i := 1; i <= 15; i++ {
		name := fmt.Sprintf("F%02d", i)
		messages[name] = []imapmock.Message{imapmock.NewMessage("Mail "+name, "Body "+name)}
	}
	policy := mockPolicy()
	policy.SelectedFolder = 5 * time.Second
	policy.OtherFolder = 200 * time.Millisecond
	policy.InboxPoll = 5 * time.Second
	policy.InboxIdleSafety = 5 * time.Second
	policy.FolderListFresh = 10 * time.Second
	env := newSyncEnv(t, []string{"IMAP4rev1", "CONDSTORE"}, false, false, messages, policy)
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for i := 1; i <= 15; i++ {
		name := fmt.Sprintf("F%02d", i)
		if i == 14 {
			env.tt.Scroll(ui.Point{X: 100, Y: 400}, 0, 180)
			env.tt.Frame()
		}
		if err := env.tt.Click(name); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		uitest.Wait(t, env.tt, "cached "+name, func() bool {
			return env.app.Snapshot().Box.Folder == name && env.tt.HasText("Mail "+name)
		})
	}
	env.tt.Scroll(ui.Point{X: 100, Y: 400}, 0, -180)
	env.tt.Frame()
	if err := env.tt.Click("收件箱"); err != nil {
		t.Fatal(err)
	}
	uitest.Wait(t, env.tt, "inbox selected after sweep", func() bool { return env.app.Snapshot().Box.Folder == "INBOX" })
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
	uitest.Wait(t, env.tt, "bounded low-frequency folder probes", func() bool {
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
	uitest.CheckClean(t, env.tt)
}

func TestPrefetchYieldsToManualRefreshWithoutReconnect(t *testing.T) {
	env := newSyncEnv(t,
		[]string{"IMAP4rev1", "CONDSTORE"}, false, true,
		map[string][]imapmock.Message{"INBOX": {
			imapmock.NewMessage("Prefetch one", "Body one"),
			imapmock.NewMessage("Prefetch two", "Body two"),
			imapmock.NewMessage("Prefetch three", "Body three"),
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
	uitest.Wait(t, env.tt, "sync and prefetch starts", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})
	env.srv.Append("INBOX", imapmock.NewMessage("Manual priority", "Manual body"))
	before := len(env.srv.Commands())
	env.tt.KeyPress(ui.Ctrl, ui.KeyR)
	env.srv.SetHook(nil)
	close(release)
	uitest.WaitLimit(t, env.tt, "manual refresh runs before remaining prefetch", 2*time.Second, func() bool {
		b := env.app.Snapshot().Box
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
	uitest.Wait(t, env.tt, "prefetch resumes and caches all bodies", func() bool {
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
	uitest.CheckClean(t, env.tt)
}

func TestGmailEmptyViewsDoNotStaySyncing(t *testing.T) {
	env := newSyncEnvWithOptions(t, imapmock.Options{
		Caps:           []string{"IMAP4rev1", "X-GM-EXT-1"},
		ListAttributes: map[string]string{"All": "\\All", "Stars": "\\Flagged", "Drafts": "\\Drafts"},
	}, false, map[string][]imapmock.Message{
		"All":   {{Subject: "Inbox", GmailID: "51", GmailThread: "52", GmailLabels: "\\Inbox"}},
		"INBOX": nil, "Stars": nil, "Drafts": nil,
	}, mockPolicy())
	uitest.Wait(t, env.tt, "initial inbox", func() bool { return env.tt.HasText("Inbox") })
	for i, folder := range []string{"Stars", "Drafts", "Stars", "Drafts"} {
		if i == 2 {
			env.srv.ResetCommands()
		}
		label := map[string]string{"Stars": "已加星标", "Drafts": "草稿箱"}[folder]
		if err := env.tt.Click(label); err != nil {
			t.Fatal(err, env.tt.Texts())
		}
		if i < 2 {
			uitest.Wait(t, env.tt, "first sync "+folder, func() bool {
				return env.app.Snapshot().Box.Folder == folder && env.tt.HasText("当前文件夹为空") && env.app.Snapshot().Status == "同步完成" && countCommands(env.srv, "FETCH") >= i+2
			})
		} else {
			uitest.Wait(t, env.tt, "local empty page "+folder, func() bool {
				if env.tt.HasText("正在同步…") || env.tt.HasText("正在同步邮件…") || env.tt.HasText("正在刷新邮件…") {
					t.Fatal(folder, env.tt.Texts())
				}
				return env.app.Snapshot().Box.Folder == folder && env.tt.HasText("当前文件夹为空")
			})
		}
	}
	assertNoCommands(t, env.srv, "EXAMINE", "FETCH", "UID FETCH", "UID SEARCH")
}

func TestSidebarUnreadBeyondFirstPage(t *testing.T) {
	for _, listStatus := range []bool{false, true} {
		t.Run(fmt.Sprint("LIST-STATUS=", listStatus), func(t *testing.T) {
			caps := []string{"IMAP4rev1"}
			if listStatus {
				caps = append(caps, "LIST-STATUS")
			}
			msgs := map[string][]imapmock.Message{"Empty": nil}
			for folder, n := range map[string]int{"INBOX": 105, "Archive": 7} {
				for i := range n {
					msgs[folder] = append(msgs[folder], imapmock.NewMessage(fmt.Sprintf("%s mail %d", folder, i), "Sample body"))
				}
			}
			env := newSyncEnv(t, caps, false, false, msgs, mockPolicy())
			uitest.Wait(t, env.tt, "server counts before opening archive", func() bool {
				b := env.app.Snapshot().Box
				return len(b.Items) == 100 && b.More && env.tt.HasExactText("105") && env.tt.HasExactText("7") && !env.tt.HasExactText("0")
			})
			if listStatus && env.srv.CommandCount("STATUS") != 0 {
				t.Fatal("duplicate STATUS", env.srv.Commands())
			}
			if countCommands(env.srv, "EXAMINE", "ARCHIVE") != 0 {
				t.Fatal("unread counts opened the folder")
			}
			if err := env.tt.Click("INBOX mail 104"); err != nil {
				t.Fatal(err, env.tt.Texts())
			}
			uitest.Wait(t, env.tt, "read updates count", func() bool {
				return env.tt.HasExactText("104") && !env.tt.HasExactText("105") && env.tt.HasExactText("7")
			})
		})
	}
}

func TestSidebarSyncModeAndLastSuccess(t *testing.T) {
	for _, mode := range []string{"IMAP IDLE", "IMAP 轮询"} {
		t.Run(mode, func(t *testing.T) {
			caps := []string{"IMAP4rev1"}
			if mode == "IMAP IDLE" {
				caps = append(caps, "IDLE")
			}
			env := newSyncEnv(t, caps, false, false, map[string][]imapmock.Message{"INBOX": {imapmock.NewMessage("hello", "body")}}, mockPolicy())
			uitest.Wait(t, env.tt, "sync mode and time", func() bool {
				account, ok := env.tt.AccessByRole(ui.RoleButton, "Mock")
				if ok && strings.Contains(account.Description, mode) {
					for _, line := range strings.Split(account.Description, "\n") {
						if timestamp, ok := strings.CutPrefix(line, "上次同步成功："); ok {
							_, err := time.Parse("2006-01-02 15:04:05", timestamp)
							return err == nil && !env.tt.HasText(mode) && !env.tt.HasText(timestamp)
						}
					}
				}
				return false
			})
		})
	}
}
