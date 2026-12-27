package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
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

func startOfflineIMAP(t *testing.T, caps imap.CapSet, folders ...string) (*x509.CertPool, string, *imapmemserver.User) {
	t.Helper()
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	mem := imapmemserver.New()
	u := imapmemserver.NewUser("user", "test")
	for _, folder := range folders {
		if err := u.Create(folder, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(u)
	srv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, Caps: caps})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srv.Close()
		ln.Close()
	})
	go srv.Serve(ln)
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	return roots, net.JoinHostPort(host, port), u
}

func appendOfflineMessage(t *testing.T, u *imapmemserver.User, folder, subject, body string) {
	t.Helper()
	raw := fmt.Sprintf("From: sender@example.org\r\nSubject: %s\r\nContent-Type: text/plain\r\n\r\n%s", subject, body)
	if _, err := u.Append(folder, strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

func offlineAccount(proxy *toggleIMAPProxy) mc.Account {
	host, port := proxy.address()
	return mc.Account{ID: "local", Name: "Local", Email: "user@example.org",
		Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
}

func inspectFolder(t *testing.T, roots *x509.CertPool, target, folder string) []mc.Summary {
	t.Helper()
	host, port, _ := net.SplitHostPort(target)
	ac := mc.Account{ID: "inspect", Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"}}
	client := mc.Client{Secrets: fakeSecrets{}, Roots: roots}
	items, err := client.List(t.Context(), ac, folder, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func findSummary(items []mc.Summary, subject string) (mc.Summary, bool) {
	for _, s := range items {
		if s.Subject == subject {
			return s, true
		}
	}
	return mc.Summary{}, false
}

func loadFolder(t *testing.T, a *app, ac mc.Account, folder string) []mc.Summary {
	t.Helper()
	page, err := a.disk.Load(t.Context(), ac, folder, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func closeOfflineApp(a *app) {
	if a == nil {
		return
	}
	a.stop()
	a.stopPrefetch()
	a.stopSync()
	a.stopQueue()
	if a.disk != nil {
		a.disk.Close()
		a.disk = nil
	}
}

func TestOfflineQueueThroughView(t *testing.T) {
	roots, target, user := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, "INBOX", "Archive", "Trash")
	appendOfflineMessage(t, user, "INBOX", "Project", "Local message")
	appendOfflineMessage(t, user, "INBOX", "Second", "Other body")
	appendOfflineMessage(t, user, "INBOX", "Third", "Third body")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	dir := t.TempDir()
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	var err error
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeOfflineApp(a) }()
	tt := ui.NewTester(a.start, 1200, 750)
	tt.SetSystemMenus(true)
	waitUI(t, tt, "initial sync and prefetch", func() bool {
		b := a.box.Peek()
		if len(b.Items) != 3 || a.locked.Peek() {
			return false
		}
		for _, s := range b.Items {
			if !s.Cached || s.Preview == "" {
				return false
			}
		}
		return a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 0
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
	waitUI(t, tt, "cached open marks read optimistically", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return ok && s.Seen && a.message.Peek() != nil && a.message.Peek().Body == "Local message" &&
			a.queuePending.Peek() == 1 && !a.locked.Peek()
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
	waitUI(t, tt, "context menu marks the right message", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Second")
		return ok && s.Seen && a.chosen.Peek().UID != 0 && !a.locked.Peek() &&
			a.queuePending.Peek() == 2 && lenQueue(t, a) == 2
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
	waitUI(t, tt, "move to archive updates the list", func() bool {
		b := a.box.Peek()
		_, hasProject := findSummary(b.Items, "Project")
		return !hasProject && a.chosen.Peek().UID == 0 && a.queuePending.Peek() == 3 &&
			lenQueue(t, a) == 3 && !a.locked.Peek()
	})
	if _, ok := findSummary(loadFolder(t, a, ac, "INBOX"), "Project"); ok {
		t.Fatal("moved message remained in the cached source folder")
	}

	// Open a third cached message and delete it with the toolbar.
	if err := tt.Click("Third"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "third message opens offline", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Third")
		return ok && s.Seen && a.message.Peek() != nil && a.message.Peek().Body == "Third body" &&
			a.queuePending.Peek() == 4 && lenQueue(t, a) == 4 && !a.locked.Peek()
	})
	if err := tt.Click("移至废纸篓"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "delete to trash updates the list", func() bool {
		b := a.box.Peek()
		items := b.Items
		_, hasProject := findSummary(items, "Project")
		_, hasThird := findSummary(items, "Third")
		return len(items) == 1 && !hasProject && !hasThird && a.chosen.Peek().UID == 0 &&
			a.queuePending.Peek() == 5 && lenQueue(t, a) == 5 && !a.locked.Peek()
	})
	if !tt.HasText("待同步 5 项") || !tt.HasText("重试") {
		t.Fatal("queued count or retry action missing", tt.Texts())
	}
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantOps := []struct{ action, target, subject string }{
		{mailcache.ActionSeen, "true", "Project"},
		{mailcache.ActionSeen, "true", "Second"},
		{mailcache.ActionMove, "Archive", "Project"},
		{mailcache.ActionSeen, "true", "Third"},
		{mailcache.ActionMove, "Trash", "Third"},
	}
	if len(ops) != len(wantOps) {
		t.Fatalf("wrong queue length: %+v", ops)
	}
	for i, want := range wantOps {
		op := ops[i]
		if op.Action != want.action || op.Target != want.target || op.AccountID != ac.ID || op.Folder != "INBOX" ||
			op.Scope != mailcache.Scope(ac) || op.Validity == 0 || op.UID == 0 || op.Failed {
			t.Fatalf("operation %d wrong: %+v", i, op)
		}
		if _, ok := findSummary(loadFolder(t, a, ac, "INBOX"), want.subject); ok && want.action == mailcache.ActionMove {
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
	closeOfflineApp(a)
	a = newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	tt = ui.NewTester(a.start, 1200, 750)
	tt.SetSystemMenus(true)
	waitUI(t, tt, "offline restart restores the queue and optimistic state", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Second")
		return len(b.Items) == 1 && ok && s.Seen && a.queuePending.Peek() == 5 &&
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
	waitUI(t, tt, "queue replays after retry", func() bool {
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 0 && a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 0 &&
			!a.locked.Peek() && tt.HasText("待同步操作已完成")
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
	waitUI(t, tt, "archive folder shows the replayed message", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return b.Folder == "Archive" && len(b.Items) == 1 && ok && s.Seen
	})
	if err := tt.Click("已删除"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "trash folder shows the replayed message", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Third")
		return b.Folder == "Trash" && len(b.Items) == 1 && ok && s.Seen
	})
	checkClean(t, tt)
}

func lenQueue(t *testing.T, a *app) int {
	t.Helper()
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(ops)
}

func TestOfflineQueueReplaysOnStartup(t *testing.T) {
	roots, target, user := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, "INBOX", "Archive")
	appendOfflineMessage(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	dir := t.TempDir()
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	var err error
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeOfflineApp(a) }()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "initial sync", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && a.queuePending.Peek() == 0 && !a.locked.Peek()
	})
	proxy.SetOnline(false)
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "offline open queues seen", func() bool {
		s, ok := findSummary(a.box.Peek().Items, "Project")
		return ok && s.Seen && a.queuePending.Peek() == 1 && lenQueue(t, a) == 1 && !a.locked.Peek()
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "offline archive queues move", func() bool {
		return len(a.box.Peek().Items) == 0 && a.queuePending.Peek() == 2 && lenQueue(t, a) == 2 && !a.locked.Peek()
	})

	// Restart with the network available: startup replays the queue before
	// refreshing the current folder.
	closeOfflineApp(a)
	proxy.SetOnline(true)
	a = newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.restoreFolders()
	tt = ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "startup replays queued operations", func() bool {
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 0 && a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 0 &&
			!a.locked.Peek() && len(a.box.Peek().Items) == 0 && !tt.HasText("Project")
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
	waitUI(t, tt, "archive opens after startup replay", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return b.Folder == "Archive" && ok && s.Seen
	})
	checkClean(t, tt)
}

func TestQueuePermanentFailureThroughView(t *testing.T) {
	roots, target, user := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapListStatus: {}}, "INBOX", "Archive")
	appendOfflineMessage(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	var err error
	a.disk, err = mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeOfflineApp(a) }()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "initial sync", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && a.queuePending.Peek() == 0 && !a.locked.Peek()
	})
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "open marks seen", func() bool {
		s, ok := findSummary(a.box.Peek().Items, "Project")
		return ok && s.Seen && a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 0 && !a.locked.Peek()
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "unsupported move becomes a permanent failure", func() bool {
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 1 && ops[0].Failed && a.queuePending.Peek() == 0 &&
			a.queueFailed.Peek() == 1 && !a.locked.Peek() && tt.HasText("服务器不支持安全移动") &&
			tt.HasText("1 项操作未同步") && tt.HasText("放弃未同步")
	})
	ops, err := a.disk.Operations(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ops[0].Reason, "服务器不支持安全移动") || ops[0].Action != mailcache.ActionMove {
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
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "refresh keeps the permanent failure", func() bool {
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 1 && ops[0].Failed && a.queueFailed.Peek() == 1 && !a.locked.Peek()
	})
	if inbox := inspectFolder(t, roots, target, "INBOX"); len(inbox) != 1 {
		t.Fatal("failed refresh retried the refused move", inbox)
	}
	// Abandoning the failure lets the next refresh show server truth again.
	if err := tt.Click("放弃未同步"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "abandon restores server state", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return ok && s.Seen && a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 0 &&
			!a.locked.Peek() && lenQueue(t, a) == 0
	})
	checkClean(t, tt)
}

func TestQueueUIDValidityConflictThroughView(t *testing.T) {
	roots, target, user := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, "INBOX", "Archive")
	appendOfflineMessage(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	serverItems := inspectFolder(t, roots, target, "INBOX")
	if len(serverItems) != 1 {
		t.Fatal(serverItems)
	}
	actual := serverItems[0]
	dir := t.TempDir()
	seed, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = seed.EnqueueOperation(t.Context(), ac, "INBOX", mc.Summary{UID: actual.UID, Validity: actual.Validity + 1}, mailcache.ActionSeen, "true"); err != nil {
		t.Fatal(err)
	}
	seed.Close()
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	a.disk, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeOfflineApp(a) }()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "stale UIDVALIDITY is reported", func() bool {
		ops, err := a.disk.Operations(t.Context())
		if err != nil || len(ops) != 1 || !ops[0].Failed || a.queueFailed.Peek() != 1 || a.locked.Peek() {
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
	checkClean(t, tt)
}

func TestQueueAccountChangeConflictThroughView(t *testing.T) {
	roots, target, user := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}}, "INBOX", "Archive")
	appendOfflineMessage(t, user, "INBOX", "Project", "Local message")
	proxy := newToggleIMAPProxy(t, target)
	ac := offlineAccount(proxy)
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	a := newApp(mc.Store{Secrets: fakeSecrets{}}, cfg)
	a.client.Roots = roots
	var err error
	a.disk, err = mailcache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeOfflineApp(a) }()
	tt := ui.NewTester(a.start, 1200, 750)
	waitUI(t, tt, "initial sync", func() bool {
		b := a.box.Peek()
		s, ok := findSummary(b.Items, "Project")
		return len(b.Items) == 1 && ok && s.Cached && a.queuePending.Peek() == 0 && !a.locked.Peek()
	})
	proxy.SetOnline(false)
	if err := tt.Click("Project"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "offline open queues seen", func() bool {
		s, ok := findSummary(a.box.Peek().Items, "Project")
		return ok && s.Seen && a.queuePending.Peek() == 1 && lenQueue(t, a) == 1 && !a.locked.Peek()
	})
	if err := tt.Click("归档邮件"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	waitUI(t, tt, "offline archive queues move", func() bool {
		return len(a.box.Peek().Items) == 0 && a.queuePending.Peek() == 2 && lenQueue(t, a) == 2 && !a.locked.Peek()
	})
	changed := cfg
	changed.Accounts = append([]mc.Account(nil), cfg.Accounts...)
	changed.Accounts[0].Incoming.Username = "renamed-user"
	a.updateConfig(changed)
	waitUI(t, tt, "changed login stops the old queue", func() bool {
		ops, err := a.disk.Operations(t.Context())
		return err == nil && len(ops) == 2 && ops[0].Failed && ops[1].Failed &&
			a.queuePending.Peek() == 0 && a.queueFailed.Peek() == 2 && !a.locked.Peek() &&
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
	checkClean(t, tt)
}
