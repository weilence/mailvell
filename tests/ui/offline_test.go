package ui_test

import (
	"crypto/x509"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

type toggleIMAPProxy struct {
	target string
	ln     net.Listener
	mu     sync.Mutex
	online bool
	closed bool
	conns  map[net.Conn]struct{}
	wg     sync.WaitGroup
}

func newToggleIMAPProxy(t *testing.T, target string) *toggleIMAPProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &toggleIMAPProxy{target: target, ln: ln, online: true, conns: map[net.Conn]struct{}{}}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p.wg.Add(1)
			go func() {
				defer p.wg.Done()
				p.handle(c)
			}()
		}
	}()
	t.Cleanup(p.Close)
	return p
}

func (p *toggleIMAPProxy) address() (string, string) {
	host, port, _ := net.SplitHostPort(p.ln.Addr().String())
	return host, port
}

func (p *toggleIMAPProxy) SetOnline(online bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.online = online
	if !online {
		for c := range p.conns {
			c.Close()
		}
	}
}

func (p *toggleIMAPProxy) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.online = false
	for c := range p.conns {
		c.Close()
	}
	p.mu.Unlock()
	p.ln.Close()
	p.wg.Wait()
}

func (p *toggleIMAPProxy) handle(c net.Conn) {
	defer c.Close()
	p.mu.Lock()
	if !p.online {
		p.mu.Unlock()
		return
	}
	p.conns[c] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, c)
		p.mu.Unlock()
	}()
	up, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer up.Close()
	p.mu.Lock()
	if !p.online {
		p.mu.Unlock()
		return
	}
	p.conns[up] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, up)
		p.mu.Unlock()
	}()
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(up, c)
		if tcp, ok := up.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(c, up)
		if tcp, ok := c.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	c.Close()
	up.Close()
	<-done
}

func offlineAccount(proxy *toggleIMAPProxy) account.Account {
	host, port := proxy.address()
	return account.Account{ID: "local", Name: "Local", Email: "user@example.org",
		Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
}

func inspectFolder(t *testing.T, roots *x509.CertPool, target, folder string) []mail.Summary {
	t.Helper()
	host, port, _ := net.SplitHostPort(target)
	ac := account.Account{ID: "inspect", Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	client := loopbackClient(ac, roots)
	items, err := client.List(t.Context(), ac, folder, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func findSummary(items []mail.Summary, subject string) (mail.Summary, bool) {
	for _, s := range items {
		if s.Subject == subject {
			return s, true
		}
	}
	return mail.Summary{}, false
}

func loadFolder(t *testing.T, a *inboxSession, ac account.Account, folder string) []mail.Summary {
	t.Helper()
	page, err := a.disk.Load(t.Context(), ac, folder, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func TestOfflineQueueThroughView(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, false, "INBOX", "Archive", "Trash")
	roots, target, user := server.Roots, server.Addr, server.User
	imapmock.Append(t, user, "INBOX", "Project", "Local message")
	imapmock.Append(t, user, "INBOX", "Second", "Other body")
	imapmock.Append(t, user, "INBOX", "Third", "Third body")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)

	dir := t.TempDir()
	a, tt := openInbox(t, dir, ac, loopbackClient(ac, roots), false)
	tt.SetSystemMenus(true)
	uitest.Wait(t, tt, "initial sync and prefetch", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		if len(b.Items) != 3 || frame.Locked {
			return false
		}
		for _, s := range b.Items {
			if !s.Cached || s.Preview == "" {
				return false
			}
		}
		return frame.QueuePending == 0 && frame.QueueFailed == 0
	})
	if ops, err := a.disk.Operations(t.Context()); err != nil || len(ops) != 0 {
		t.Fatalf("prefetch queued operations: %+v %v", ops, err)
	}
	for _, s := range inspectFolder(t, roots, target, "INBOX") {
		if s.Seen {
			t.Fatal("prefetch changed the server seen flag")
		}
	}

	// Everything below runs with the server unreachable.
	proxy.SetOnline(false)
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "cached open marks read optimistically", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return ok && s.Seen && frame.MessageBody == "Local message" &&
			frame.QueuePending == 1 && !frame.Locked && tt.HasText("待同步 1 项")
	})
	if !tt.HasText("标为未读") || !tt.HasText("待同步 1 项") {
		t.Fatal("missing optimistic seen state or queued status", tt.Texts())
	}
	if s, ok := findSummary(loadFolder(t, a, ac, "INBOX"), "Project"); !ok || !s.Seen {
		t.Fatal("seen intent not persisted in the local cache", s, ok)
	}
	if s, ok := findSummary(inspectFolder(t, roots, target, "INBOX"), "Project"); !ok || s.Seen {
		t.Fatal("offline open changed the server", s, ok)
	}

	// Right-click another message: the target changes without moving the
	// selection, and the optimistic flag and queue order update immediately.
	secondRect, ok := tt.Find("Second")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.RightClickAt(secondRect.Center())
	if err := tt.ChooseMenuItem("标为已读"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	uitest.Wait(t, tt, "context menu marks the right message", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Second")
		return ok && s.Seen && frame.Chosen.UID != 0 && !frame.Locked &&
			frame.QueuePending == 2 && lenQueue(t, a) == 2
	})
	if !tt.HasText("Local message") {
		t.Fatal("marking another message changed the open body", tt.Texts())
	}

	// Move the selected message to Archive through the toolbar menu.
	if err := tt.Click("移动到"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.ChooseMenuItem("归档"); err != nil {
		t.Fatal(err, tt.Menu())
	}
	uitest.Wait(t, tt, "move to archive updates the list", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		_, hasProject := findSummary(b.Items, "Project")
		return !hasProject && frame.Chosen.UID == 0 && frame.QueuePending == 3 &&
			lenQueue(t, a) == 3 && !frame.Locked
	})
	if _, ok := findSummary(loadFolder(t, a, ac, "INBOX"), "Project"); ok {
		t.Fatal("moved message remained in the cached source folder")
	}

	// Open a third cached message and delete it with the toolbar.
	if err := tt.Click("Third"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "third message opens offline", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Third")
		return ok && s.Seen && frame.MessageBody == "Third body" &&
			frame.QueuePending == 4 && lenQueue(t, a) == 4 && !frame.Locked
	})
	if err := tt.Click("移至废纸篓"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "delete to trash updates the list", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		items := b.Items
		_, hasProject := findSummary(items, "Project")
		_, hasThird := findSummary(items, "Third")
		return len(items) == 1 && !hasProject && !hasThird && frame.Chosen.UID == 0 &&
			frame.QueuePending == 5 && lenQueue(t, a) == 5 && !frame.Locked && tt.HasText("待同步 5 项")
	})
	if !tt.HasText("待同步 5 项") || !tt.HasText("重试") {
		t.Fatal("queued count or retry action missing", tt.Texts())
	}
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantOps := []struct{ action, target, subject string }{
		{storage.ActionSeen, "true", "Project"},
		{storage.ActionSeen, "true", "Second"},
		{storage.ActionMove, "Archive", "Project"},
		{storage.ActionSeen, "true", "Third"},
		{storage.ActionMove, "Trash", "Third"},
	}
	if len(ops) != len(wantOps) {
		t.Fatalf("wrong queue length: %+v", ops)
	}
	for i, want := range wantOps {
		op := ops[i]
		if op.Action != want.action || op.Target != want.target || op.AccountID != ac.ID || op.Folder != "INBOX" ||
			op.Scope != storage.Scope(ac) || op.Validity == 0 || op.UID == 0 || op.Failed {
			t.Fatalf("operation %d wrong: %+v", i, op)
		}
		if _, ok := findSummary(loadFolder(t, a, ac, "INBOX"), want.subject); ok && want.action == storage.ActionMove {
			t.Fatal("move remained in local cache")
		}
	}
	localInbox := loadFolder(t, a, ac, "INBOX")
	if len(localInbox) != 1 || localInbox[0].Subject != "Second" || !localInbox[0].Seen {
		t.Fatalf("wrong local inbox after offline operations: %+v", localInbox)
	}
	serverInbox := inspectFolder(t, roots, target, "INBOX")
	if len(serverInbox) != 3 {
		t.Fatal("offline operations reached the server", serverInbox)
	}
	for _, s := range serverInbox {
		if s.Seen {
			t.Fatal("offline operations changed server flags", s)
		}
	}

	// Restart without network: the optimistic state and the queue persist.
	a.close()
	a, tt = openInbox(t, dir, ac, loopbackClient(ac, roots), false)
	tt.SetSystemMenus(true)
	uitest.Wait(t, tt, "offline restart restores the queue and optimistic state", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Second")
		return len(b.Items) == 1 && ok && s.Seen && frame.QueuePending == 5 &&
			!tt.HasText("Project") && tt.HasText("同步未完成") && tt.HasText("待同步 5 项")
	})
	if ops, err := a.disk.Operations(t.Context()); err != nil || len(ops) != len(wantOps) {
		t.Fatalf("queue lost across restart: %+v %v", ops, err)
	}

	// Recovering the network and pressing 重试 replays the queue in order.
	proxy.SetOnline(true)
	if err := tt.Click("重试"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "queue replays after retry", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 0 && frame.QueuePending == 0 && frame.QueueFailed == 0 &&
			!frame.Locked && !tt.HasText("待同步 5 项") && !tt.HasText("重试")
	})
	serverInbox = inspectFolder(t, roots, target, "INBOX")
	if len(serverInbox) != 1 {
		t.Fatalf("server inbox after replay: %+v", serverInbox)
	}
	back, ok := findSummary(serverInbox, "Second")
	if !ok || !back.Seen {
		t.Fatal("queued seen operations did not reach the server", serverInbox)
	}
	archive := inspectFolder(t, roots, target, "Archive")
	if project, ok := findSummary(archive, "Project"); !ok || !project.Seen || len(archive) != 1 {
		t.Fatal("archive replay wrong", archive)
	}
	trash := inspectFolder(t, roots, target, "Trash")
	if third, ok := findSummary(trash, "Third"); !ok || !third.Seen || len(trash) != 1 {
		t.Fatal("trash replay wrong", trash)
	}
	if inboxLocal := loadFolder(t, a, ac, "INBOX"); len(inboxLocal) != 1 || !inboxLocal[0].Seen {
		t.Fatalf("local inbox after replay wrong: %+v", inboxLocal)
	}

	if err := tt.Click("归档"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "archive folder shows the replayed message", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return b.Folder == "Archive" && len(b.Items) == 1 && ok && s.Seen
	})
	if err := tt.Click("已删除"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "trash folder shows the replayed message", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Third")
		return b.Folder == "Trash" && len(b.Items) == 1 && ok && s.Seen
	})
	uitest.CheckClean(t, tt)
}

func lenQueue(t *testing.T, a *inboxSession) int {
	t.Helper()
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(ops)
}

func TestOfflineQueueReplaysOnStartup(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX", "Archive")
	roots, target, user := server.Roots, server.Addr, server.User
	imapmock.Append(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)

	dir := t.TempDir()
	a, tt := openInbox(t, dir, ac, loopbackClient(ac, roots), false)
	uitest.Wait(t, tt, "initial sync", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && frame.QueuePending == 0 && !frame.Locked
	})
	proxy.SetOnline(false)
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "offline open queues seen", func() bool {
		frame := a.Snapshot()
		s, ok := findSummary(frame.Box.Items, "Project")
		return ok && s.Seen && frame.QueuePending == 1 && lenQueue(t, a) == 1 && !frame.Locked
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "offline archive queues move", func() bool {
		frame := a.Snapshot()
		return len(frame.Box.Items) == 0 && frame.QueuePending == 2 && lenQueue(t, a) == 2 && !frame.Locked
	})

	// Restart with the network available: startup replays the queue before
	// refreshing the current folder.
	a.close()
	proxy.SetOnline(true)
	a, tt = openInbox(t, dir, ac, loopbackClient(ac, roots), false)
	uitest.Wait(t, tt, "startup replays queued operations", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 0 && frame.QueuePending == 0 && frame.QueueFailed == 0 &&
			!frame.Locked && len(frame.Box.Items) == 0 && !tt.HasText("Project")
	})
	if inbox := inspectFolder(t, roots, target, "INBOX"); len(inbox) != 0 {
		t.Fatal("startup replay left mail in the inbox", inbox)
	}
	archive := inspectFolder(t, roots, target, "Archive")
	if project, ok := findSummary(archive, "Project"); !ok || !project.Seen || len(archive) != 1 {
		t.Fatal("startup replay did not move the message", archive)
	}
	if err := tt.Click("归档"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "archive opens after startup replay", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return b.Folder == "Archive" && ok && s.Seen
	})
	uitest.CheckClean(t, tt)
}

func TestQueuePermanentFailureThroughView(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapListStatus: {}}, false, "INBOX", "Archive")
	roots, target, user := server.Roots, server.Addr, server.User
	imapmock.Append(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)

	a, tt := openInbox(t, t.TempDir(), ac, loopbackClient(ac, roots), false)
	uitest.Wait(t, tt, "initial sync", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && frame.QueuePending == 0 && !frame.Locked
	})
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "open marks seen", func() bool {
		frame := a.Snapshot()
		s, ok := findSummary(frame.Box.Items, "Project")
		return ok && s.Seen && frame.QueuePending == 0 && frame.QueueFailed == 0 && !frame.Locked
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "unsupported move becomes a permanent failure", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 1 && ops[0].Failed && frame.QueuePending == 0 &&
			frame.QueueFailed == 1 && !frame.Locked && tt.HasText("服务器不支持安全移动") &&
			tt.HasText("1 项操作未同步") && tt.HasText("放弃未同步")
	})
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ops[0].Reason, "服务器不支持安全移动") || ops[0].Action != storage.ActionMove {
		t.Fatalf("failure reason missing: %+v", ops[0])
	}
	inbox := inspectFolder(t, roots, target, "INBOX")
	if s, ok := findSummary(inbox, "Project"); !ok || !s.Seen {
		t.Fatal("unsupported move changed the server", inbox)
	}
	if archive := inspectFolder(t, roots, target, "Archive"); len(archive) != 0 {
		t.Fatal("unsupported move crossed to the wrong folder", archive)
	}
	// A refresh skips failed operations instead of retrying them silently.
	tt.KeyPress(ui.Ctrl, ui.KeyR)
	uitest.Wait(t, tt, "refresh keeps the permanent failure", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 1 && ops[0].Failed && frame.QueueFailed == 1 && !frame.Locked
	})
	if inbox := inspectFolder(t, roots, target, "INBOX"); len(inbox) != 1 {
		t.Fatal("failed refresh retried the refused move", inbox)
	}
	// Abandoning the failure lets the next refresh show server truth again.
	if err := tt.Click("放弃未同步"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "abandon restores server state", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return ok && s.Seen && frame.QueuePending == 0 && frame.QueueFailed == 0 &&
			!frame.Locked && lenQueue(t, a) == 0
	})
	uitest.CheckClean(t, tt)
}

func TestQueueUIDValidityConflictThroughView(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX", "Archive")
	roots, target, user := server.Roots, server.Addr, server.User
	imapmock.Append(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)

	serverItems := inspectFolder(t, roots, target, "INBOX")
	if len(serverItems) != 1 {
		t.Fatal(serverItems)
	}
	actual := serverItems[0]
	dir := t.TempDir()
	seed, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = seed.EnqueueOperation(t.Context(), ac, "INBOX", mail.Summary{UID: actual.UID, Validity: actual.Validity + 1}, storage.ActionSeen, "true"); err != nil {
		t.Fatal(err)
	}
	seed.Close()
	a, tt := openInbox(t, dir, ac, loopbackClient(ac, roots), false)
	uitest.Wait(t, tt, "stale UIDVALIDITY is reported", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		if err != nil || len(ops) != 1 || !ops[0].Failed || frame.QueueFailed != 1 || frame.Locked {
			return false
		}
		return strings.Contains(ops[0].Reason, "UIDVALIDITY") && tt.HasText("文件夹「INBOX」已更新")
	})
	ops, err := a.disk.Operations(t.Context())
	if err != nil || !strings.Contains(ops[0].Reason, "请刷新后重试") {
		t.Fatalf("wrong directory-change reason: %+v %v", ops, err)
	}
	serverItems = inspectFolder(t, roots, target, "INBOX")
	if len(serverItems) != 1 || serverItems[0].Seen {
		t.Fatal("stale UIDVALIDITY changed the server", serverItems)
	}
	uitest.CheckClean(t, tt)
}

func TestQueueAccountChangeConflictThroughView(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, false, "INBOX", "Archive")
	roots, target, user := server.Roots, server.Addr, server.User
	imapmock.Append(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)

	a, tt := openInbox(t, t.TempDir(), ac, loopbackClient(ac, roots), false)
	uitest.Wait(t, tt, "initial sync", func() bool {
		frame := a.Snapshot()
		b := frame.Box
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && frame.QueuePending == 0 && !frame.Locked
	})
	proxy.SetOnline(false)
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "offline open queues seen", func() bool {
		frame := a.Snapshot()
		s, ok := findSummary(frame.Box.Items, "Project")
		return ok && s.Seen && frame.QueuePending == 1 && lenQueue(t, a) == 1 && !frame.Locked
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	uitest.Wait(t, tt, "offline archive queues move", func() bool {
		frame := a.Snapshot()
		return len(frame.Box.Items) == 0 && frame.QueuePending == 2 && lenQueue(t, a) == 2 && !frame.Locked
	})
	changed := mc.Config{Accounts: []account.Account{ac}}
	changed.Accounts[0].Incoming.Username = "renamed-user"
	a.UpdateConfig(changed)
	uitest.Wait(t, tt, "changed login stops the old queue", func() bool {
		frame := a.Snapshot()
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 2 && ops[0].Failed && ops[1].Failed &&
			frame.QueuePending == 0 && frame.QueueFailed == 2 && !frame.Locked &&
			tt.HasText("邮箱服务器或登录名已变更")
	})
	ops, err := a.disk.Operations(t.Context())
	if err != nil || !strings.Contains(ops[0].Reason, "邮箱服务器或登录名已变更") ||
		!strings.Contains(ops[1].Reason, "前序操作未完成") {
		t.Fatalf("wrong account conflict reasons: %+v %v", ops, err)
	}
	inbox := inspectFolder(t, roots, target, "INBOX")
	if s, ok := findSummary(inbox, "Project"); !ok || s.Seen || len(inbox) != 1 {
		t.Fatal("changed account identity touched the old server", inbox)
	}
	if archive := inspectFolder(t, roots, target, "Archive"); len(archive) != 0 {
		t.Fatal("changed account identity crossed folders", archive)
	}
	uitest.CheckClean(t, tt)
}
