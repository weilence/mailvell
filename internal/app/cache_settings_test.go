package app

import (
	"bytes"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	view "github.com/weilence/mailvell/internal/ui"
)

func cacheTestAccount() account.Account {
	return account.Account{
		ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming: account.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing: account.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"},
	}
}

func seedCachedBody(t *testing.T, disk *storage.Cache, ac account.Account, folder string, s mail.Summary, raw []byte) {
	t.Helper()
	if err := disk.StorePage(t.Context(), ac, folder, storage.Page{Items: []mail.Summary{s}}, true); err != nil {
		t.Fatal(err)
	}
	if raw != nil {
		if err := disk.PutBody(t.Context(), ac, folder, s, raw); err != nil {
			t.Fatal(err)
		}
	}
}

func largeCacheBody(t *testing.T, seed int64, subject, marker string) []byte {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	data := make([]byte, 17<<20)
	if _, err := rng.Read(data); err != nil {
		t.Fatal(err)
	}
	raw, _, err := codec.BuildMessage(account.Identity{Email: "sender@example.org"}, mail.Draft{
		To: "b@example.org", Subject: subject, Body: marker + " 正文",
		Attachments: []mail.Attachment{{Name: "payload.bin", Data: data}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func waitCacheUI(t *testing.T, main, settings *ui.Tester, what string, cond func() bool) {
	t.Helper()
	waitUI(t, main, what, cond, settings)
	settings.Frame()
}
func cacheClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err, tt.Texts())
	}
}

func TestCacheSettingsPagePersistsAndPreservesFields(t *testing.T) {
	dir := t.TempDir()
	keys := testKeyring{}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: keys}
	work := cacheTestAccount()
	off := 0
	personal := work
	personal.ID, personal.Name, personal.Email = "personal", "个人邮箱", "personal@example.org"
	personal.Incoming.Username, personal.Outgoing.Username = personal.Email, personal.Email
	personal.OfflineDays = &off
	personal.CacheLimit = 2 << 30
	cfg := mc.Config{Accounts: []account.Account{work, personal}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	initial, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	// The default account omits absent cache fields; only the explicit
	// personal settings are serialized.
	if strings.Count(string(initial), `"OfflineDays"`) != 1 || strings.Count(string(initial), `"CacheLimit"`) != 1 {
		t.Fatalf("default cache fields serialized: %s", initial)
	}

	disk, err := storage.Open(filepath.Join(dir, "cache"), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	sWork := mail.Summary{UID: 1, Validity: 1, Subject: "工作邮件"}
	sPersonal := mail.Summary{UID: 1, Validity: 1, Subject: "个人邮件"}
	seedCachedBody(t, disk, work, "INBOX", sWork, rawPlainMessage(sWork.Subject, "工作正文"))
	seedCachedBody(t, disk, personal, "INBOX", sPersonal, rawPlainMessage(sPersonal.Subject, "个人正文"))
	usedWork, err := disk.Usage(t.Context(), work)
	if err != nil {
		t.Fatal(err)
	}
	usedPersonal, err := disk.Usage(t.Context(), personal)
	if err != nil {
		t.Fatal(err)
	}

	a := newApp(st, cfg)
	a.disk = disk
	a.Box.Set(&mailbox{Account: work, Folder: "INBOX"})
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1280, 860)
	defer a.cancelCacheUsageReads()
	defer a.stopSync()
	defer a.stopQueue()
	settingsWin, sw := openSettingsWindow(t, tt, h)
	cacheClick(t, sw, "存储与缓存")
	waitCacheUI(t, tt, sw, "account usage loads", func() bool {
		pw, pp := a.CachePanels["work"], a.CachePanels["personal"]
		return pw != nil && pp != nil && pw.Usage.Peek().Checked && pp.Usage.Peek().Checked
	})
	sw.Frame()
	joined := strings.Join(sw.Texts(), "\n")
	for _, want := range []string{
		"存储与缓存", "工作邮箱", "个人邮箱", "自动离线范围", "正文缓存上限",
		"90 天", "5 GiB", "关闭", "2 GiB",
		"已缓存正文 " + view.FormatCacheSize(usedWork) + " / 上限 5 GiB",
		"已缓存正文 " + view.FormatCacheSize(usedPersonal) + " / 上限 2 GiB",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, sw.Texts())
		}
	}
	if a.CachePanels["work"].Offline.Peek() != "90" || a.CachePanels["work"].Limit.Peek() != view.LimitKey(5<<30) ||
		a.CachePanels["personal"].Offline.Peek() != "off" || a.CachePanels["personal"].Limit.Peek() != view.LimitKey(2<<30) {
		t.Fatalf("wrong initial selections: work=%s/%s personal=%s/%s",
			a.CachePanels["work"].Offline.Peek(), a.CachePanels["work"].Limit.Peek(),
			a.CachePanels["personal"].Offline.Peek(), a.CachePanels["personal"].Limit.Peek())
	}
	capture(t, sw, "settings-cache")

	// Changing one account saves immediately and leaves the other unchanged.
	cacheClick(t, sw, "自动离线范围 · 工作邮箱")
	cacheClick(t, sw, "关闭")
	waitCacheUI(t, tt, sw, "offline range saved", func() bool {
		ac := a.Config.Peek().Accounts[0]
		return ac.OfflineDays != nil && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.CachePanels["work"].Note.Peek() == "已保存"
	})
	if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 0 || loaded.Accounts[0].OfflineDays == nil {
		t.Fatalf("offline range not persisted: %+v %v", loaded, err)
	}
	cacheClick(t, sw, "正文缓存上限 · 工作邮箱")
	cacheClick(t, sw, "2 GiB")
	waitCacheUI(t, tt, sw, "cache limit saved", func() bool {
		ac := a.Config.Peek().Accounts[0]
		return ac.CacheLimit == 2<<30 && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.CachePanels["work"].Note.Peek() == "已保存"
	})
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Accounts[0].Incoming != work.Incoming || loaded.Accounts[0].Outgoing != work.Outgoing || loaded.Accounts[0].Email != work.Email {
		t.Fatalf("cache settings changed server configuration: %+v", loaded.Accounts[0])
	}
	if loaded.Accounts[1].OfflineWindow() != 0 || loaded.Accounts[1].CacheLimit != 2<<30 || loaded.Accounts[1].Incoming != personal.Incoming {
		t.Fatalf("other account changed: %+v", loaded.Accounts[1])
	}
	raw, err := st.Keys.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"OfflineDays": 0`) {
		t.Fatalf("explicit off missing from %s", raw)
	}
	if strings.Contains(strings.Join(sw.Texts(), "\n"), "保存失败") {
		t.Fatal(sw.Texts())
	}
	if len(keys) != 0 {
		t.Fatalf("cache settings wrote credentials: %v", keys)
	}
	checkClean(t, tt, sw)

	// Rebuilding the app from disk restores the saved selections and usage.
	reopenCfg, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	reopened := newApp(st, reopenCfg)
	reopened.disk = disk
	reopened.Box.Set(&mailbox{Account: reopenCfg.Accounts[0], Folder: "INBOX"})
	h2 := installTestWindows(t, reopened)
	tt2 := ui.NewTester(reopened.view, 1280, 860)
	defer reopened.cancelCacheUsageReads()
	defer reopened.stopSync()
	defer reopened.stopQueue()
	defer reopened.stop()
	_, sw2 := openSettingsWindow(t, tt2, h2)
	cacheClick(t, sw2, "存储与缓存")
	waitCacheUI(t, tt2, sw2, "reopened usage loads", func() bool {
		pw, pp := reopened.CachePanels["work"], reopened.CachePanels["personal"]
		return pw != nil && pp != nil && pw.Usage.Peek().Checked && pp.Usage.Peek().Checked
	})
	sw2.Frame()
	if reopened.CachePanels["work"].Offline.Peek() != "off" || reopened.CachePanels["work"].Limit.Peek() != view.LimitKey(2<<30) {
		t.Fatalf("reopened selections lost: %s/%s", reopened.CachePanels["work"].Offline.Peek(), reopened.CachePanels["work"].Limit.Peek())
	}
	joined = strings.Join(sw2.Texts(), "\n")
	if !strings.Contains(joined, "关闭") || !strings.Contains(joined, "已缓存正文 "+view.FormatCacheSize(usedWork)+" / 上限 2 GiB") {
		t.Fatalf("reopened page did not use saved settings: %v", sw2.Texts())
	}

	// Editing the account inline must preserve the new cache fields while
	// keeping the server settings and credentials intact.
	_, accT := openAccountsWindow(t, tt2, h2)
	cacheClick(t, accT, "工作邮箱")
	cacheClick(t, accT, "显示名称")
	accT.Key(ui.Cmd, ui.KeyA)
	accT.Type("重命名工作邮箱")
	cacheClick(t, accT, "保存更改")
	waitUI(t, accT, "inline account edit saved", func() bool {
		return !reopened.Locked.Peek() && reopened.Config.Peek().Accounts[0].Name == "重命名工作邮箱"
	}, tt2, sw2)
	accT.Frame()
	edited, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if edited.Accounts[0].Name != "重命名工作邮箱" || edited.Accounts[0].OfflineDays == nil || *edited.Accounts[0].OfflineDays != 0 || edited.Accounts[0].CacheLimit != 2<<30 {
		t.Fatalf("account edit lost cache settings: %+v", edited.Accounts[0])
	}
	if edited.Accounts[0].Incoming != work.Incoming || edited.Accounts[0].Outgoing != work.Outgoing {
		t.Fatalf("account edit changed server settings: %+v", edited.Accounts[0])
	}
	if len(keys) != 0 {
		t.Fatalf("editing an account with blank passwords wrote credentials: %v", keys)
	}
	if !settingsWin.IsDestroyed() && !sw.HasText("存储与缓存") {
		t.Fatal("first settings window was disturbed")
	}
	checkClean(t, tt, sw, tt2, sw2, accT)
}

func TestCacheSettingsPrefetchWindowAndManualCache(t *testing.T) {
	server := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, false, "INBOX")
	roots, addr, u := server.Roots, server.Addr, server.User
	imapmock.Append(t, u, "INBOX", "Project", "Local message")
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{
		ID: "local", Name: "Local", Email: "user@example.org",
		Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing: account.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user@example.org", Security: "TLS"},
	}
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: fakeSecrets{}}
	cfg := mc.Config{Accounts: []account.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.client.Roots = roots
	a.disk = disk
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.start, 1200, 750)
	defer func() {
		a.stop()
		a.stopPrefetch()
		a.stopSync()
		a.stopQueue()
		a.cancelCacheUsageReads()
		disk.Close()
	}()
	waitUI(t, tt, "initial sync and prefetch", func() bool {
		b := a.Box.Peek()
		return b != nil && len(b.Items) == 1 && b.Items[0].Cached
	})

	// Turn off automatic offline fetching through the settings page.
	settingsWin, sw := openSettingsWindow(t, tt, h)
	cacheClick(t, sw, "存储与缓存")
	cacheClick(t, sw, "自动离线范围 · Local")
	cacheClick(t, sw, "关闭")
	waitCacheUI(t, tt, sw, "offline disabled", func() bool {
		ac := a.Config.Peek().Accounts[0]
		return ac.OfflineDays != nil && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.CachePanels["local"].Note.Peek() == "已保存"
	})
	if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 0 || loaded.Accounts[0].OfflineDays == nil {
		t.Fatalf("offline range not persisted: %+v %v", loaded, err)
	}
	activePrefetch := a.syncs.ActivePrefetches()
	if activePrefetch != 0 {
		t.Fatal("prefetch was not cancelled after disabling automatic offline")
	}
	settingsWin.Close()
	if !settingsWin.IsDestroyed() || len(a.Box.Peek().Items) != 1 || !a.Box.Peek().Items[0].Cached {
		t.Fatal("closing settings must return to the same mail list")
	}

	// A new message in the current folder must not be fetched in the
	// background any more.
	imapmock.Append(t, u, "INBOX", "Second", "Second body")
	tt.KeyPress(ui.Ctrl, ui.KeyR)
	waitUI(t, tt, "new mail listed", func() bool {
		b := a.Box.Peek()
		return b != nil && len(b.Items) == 2 && b.Items[0].Subject == "Second" && !b.Items[0].Cached
	})
	waitUI(t, tt, "sync completes", func() bool {
		b := a.Box.Peek()
		return b != nil && len(b.Items) == 2 && a.Status.Peek() == "同步完成"
	})
	settle := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(settle) {
		runtime.Gosched()
		tt.Frame()
	}
	b := a.Box.Peek()
	if b.Items[0].Cached || !b.Items[1].Cached {
		t.Fatalf("background prefetch ran while disabled: %+v / %v", b.Items, tt.Texts())
	}
	page, err := disk.Load(t.Context(), ac, "INBOX", 0, 10)
	if err != nil || len(page.Items) != 2 || page.Items[0].Cached {
		t.Fatalf("new message cached without opening: %+v %v", page.Items, err)
	}

	// Opening the message still caches its body on demand.
	cacheClick(t, tt, "Second")
	waitUI(t, tt, "manual open caches body", func() bool {
		items, err := disk.Load(t.Context(), ac, "INBOX", 0, 10)
		return err == nil && len(items.Items) == 2 && items.Items[0].Cached && tt.HasText("Second body")
	})
	waitUI(t, tt, "offline count updates", func() bool { items := a.Box.Peek().Items; return len(items) == 2 && items[0].Cached && items[1].Cached })
	checkClean(t, tt, sw)
}

func TestCacheSettingsLowerLimitEvictsAccountBodies(t *testing.T) {
	dir := t.TempDir()
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
	work := cacheTestAccount()
	personal := work
	personal.ID, personal.Name, personal.Email = "personal", "个人邮箱", "personal@example.org"
	personal.Incoming.Username, personal.Outgoing.Username = personal.Email, personal.Email
	cfg := mc.Config{Accounts: []account.Account{work, personal}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	disk, err := storage.Open(filepath.Join(dir, "cache"), testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ctx := t.Context()
	var items []mail.Summary
	rawByUID := map[mail.LocalID][]byte{}
	for j := 0; j < 4; j++ {
		uid := mail.LocalID(j + 1)
		subject := fmt.Sprintf("大邮件 %d", j+1)
		items = append([]mail.Summary{{UID: uid, Validity: 9, Subject: subject}}, items...)
		rawByUID[uid] = largeCacheBody(t, int64(j+1), subject, "CommonNeedle")
	}
	if err := disk.StorePage(ctx, work, "INBOX", storage.Page{Items: items}, true); err != nil {
		t.Fatal(err)
	}
	for j := len(items) - 1; j >= 0; j-- {
		s := items[j]
		if err := disk.PutBody(ctx, work, "INBOX", s, rawByUID[s.UID]); err != nil {
			t.Fatal(err)
		}
	}
	sPersonal := mail.Summary{UID: 1, Validity: 1, Subject: "个人邮件"}
	rawPersonal := rawPlainMessage(sPersonal.Subject, "个人正文 UniquePersonalNeedle")
	seedCachedBody(t, disk, personal, "INBOX", sPersonal, rawPersonal)
	before, err := disk.Usage(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if before <= 64<<20 {
		t.Fatalf("seeded usage %d is not above the 64 MiB tier", before)
	}
	personalBefore, err := disk.Usage(ctx, personal)
	if err != nil {
		t.Fatal(err)
	}
	boxPage, err := disk.Load(ctx, work, "INBOX", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.disk = disk
	a.applyCacheLimits()
	a.Box.Set(&mailbox{Account: work, Folder: "INBOX", Items: boxPage.Items})
	host := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1280, 900)
	defer a.cancelCacheUsageReads()
	defer a.stopSync()
	defer a.stopQueue()
	_, sw := openSettingsWindow(t, tt, host)
	cacheClick(t, sw, "存储与缓存")
	waitCacheUI(t, tt, sw, "usage loads", func() bool {
		pw, pp := a.CachePanels["work"], a.CachePanels["personal"]
		return pw != nil && pp != nil && pw.Usage.Peek().Checked && pp.Usage.Peek().Checked
	})
	sw.Frame()
	if joined := strings.Join(sw.Texts(), "\n"); !strings.Contains(joined, "已缓存正文 "+view.FormatCacheSize(before)+" / 上限 5 GiB") {
		t.Fatalf("initial usage missing: %v", sw.Texts())
	}

	// Lowering the limit for one account must trim that account immediately
	// and refresh both the usage text and the loaded list markers.
	cacheClick(t, sw, "正文缓存上限 · 工作邮箱")
	cacheClick(t, sw, "64 MiB")
	waitCacheUI(t, tt, sw, "lowered limit saved", func() bool {
		ac := a.Config.Peek().Accounts[0]
		return ac.CacheLimit == 64<<20 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.CachePanels["work"].Note.Peek() == "已保存"
	})
	if loaded, err := st.Load(); err != nil || loaded.Accounts[0].CacheLimit != 64<<20 || loaded.Accounts[1].CacheLimit != 0 {
		t.Fatalf("lowered limit not persisted: %+v %v", loaded, err)
	}
	after, err := disk.Usage(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if after > 64<<20 || after >= before {
		t.Fatalf("limit not enforced: before=%d after=%d limit=%d", before, after, int64(64<<20))
	}
	waitCacheUI(t, tt, sw, "usage updates in UI", func() bool {
		u := a.CachePanels["work"].Usage.Peek()
		return u.Checked && u.Used == after && a.CachePanels["work"].Limit.Peek() == view.LimitKey(64<<20)
	})
	sw.Frame()
	joined := strings.Join(sw.Texts(), "\n")
	if !strings.Contains(joined, "已缓存正文 "+view.FormatCacheSize(after)+" / 上限 64 MiB") {
		t.Fatalf("updated usage missing: %v", sw.Texts())
	}
	if strings.Contains(joined, view.FormatCacheSize(before)+" / 上限 64 MiB") {
		t.Fatalf("stale usage still shown: %v", sw.Texts())
	}
	// Account B keeps its body, usage and cached markers.
	pageP, err := disk.Load(ctx, personal, "INBOX", 0, 10)
	if err != nil || len(pageP.Items) != 1 || !pageP.Items[0].Cached {
		t.Fatalf("personal body evicted: %+v %v", pageP.Items, err)
	}
	if got, err := disk.Body(ctx, personal, "INBOX", pageP.Items[0]); err != nil || !bytes.Equal(got, rawPersonal) {
		t.Fatalf("personal body changed: %v", err)
	}
	if u := a.CachePanels["personal"].Usage.Peek(); !u.Checked || u.Used != personalBefore {
		t.Fatalf("personal usage changed: %+v want %d", u, personalBefore)
	}
	if !strings.Contains(joined, "已缓存正文 "+view.FormatCacheSize(personalBefore)+" / 上限 5 GiB") {
		t.Fatalf("personal usage text changed: %v", tt.Texts())
	}
	// Account A keeps summaries, previews, attachment markers and searchable
	// text for evicted bodies.
	pageW, err := disk.Load(ctx, work, "INBOX", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	evicted := 0
	for _, s := range pageW.Items {
		if s.Cached {
			continue
		}
		evicted++
		if s.Subject == "" || s.Preview == "" || !s.HasAttachments {
			t.Fatalf("evicted message lost metadata: %+v", s)
		}
	}
	if evicted == 0 {
		t.Fatalf("no body evicted for work: %+v", pageW.Items)
	}
	result, err := disk.Search(ctx, work, "INBOX", "CommonNeedle", 50)
	if err != nil || result.Total != 4 {
		t.Fatalf("searchable text lost after eviction: %+v %v", result, err)
	}
	displayed := a.Box.Peek()
	if displayed == nil || len(displayed.Items) != 4 {
		t.Fatalf("displayed mailbox lost: %+v", displayed)
	}
	cached := 0
	for _, s := range displayed.Items {
		if s.Cached {
			cached++
		}
	}
	if cached != 4-evicted {
		t.Fatalf("displayed cached markers not refreshed: cached=%d evicted=%d", cached, evicted)
	}
	checkClean(t, tt, sw)
}

func TestCacheSettingsFailuresAndUnavailableCache(t *testing.T) {
	t.Run("save failure rolls back and reports", func(t *testing.T) {
		dir := t.TempDir()
		badPath := filepath.Join(dir, "mailboxes.json")
		if err := os.MkdirAll(badPath, 0700); err != nil {
			t.Fatal(err)
		}
		st := mc.Store{Keys: testutil.Keys, Path: badPath, Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []account.Account{ac}}
		a := newApp(st, cfg)
		a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		h := installTestWindows(t, a)
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		_, sw := openSettingsWindow(t, tt, h)
		cacheClick(t, sw, "存储与缓存")
		waitCacheUI(t, tt, sw, "usage unavailable", func() bool {
			p := a.CachePanels[ac.ID]
			return p != nil && p.Usage.Peek().Err == "本地缓存不可用"
		})
		sw.Frame()
		joined := strings.Join(sw.Texts(), "\n")
		if !strings.Contains(joined, "用量不可读 · 本地缓存不可用") || !strings.Contains(joined, "设置仍可保存") {
			t.Fatalf("missing unavailable-cache notice: %v", sw.Texts())
		}
		cacheClick(t, sw, "自动离线范围 · "+ac.Name)
		cacheClick(t, sw, "7 天")
		waitCacheUI(t, tt, sw, "save failure reported", func() bool {
			return strings.HasPrefix(a.CachePanels[ac.ID].Note.Peek(), "保存失败 · ")
		})
		sw.Frame()
		if a.CachePanels[ac.ID].Offline.Peek() != "90" || a.Config.Peek().Accounts[0].OfflineWindow() != 90 {
			t.Fatalf("failed save did not restore saved choice: %s %d", a.CachePanels[ac.ID].Offline.Peek(), a.Config.Peek().Accounts[0].OfflineWindow())
		}
		if !strings.Contains(strings.Join(sw.Texts(), "\n"), "保存失败 · ") {
			t.Fatalf("save failure not shown: %v", sw.Texts())
		}
		waitCacheUI(t, tt, sw, "save idle", func() bool { return !a.cacheSaving && len(a.cacheQueue) == 0 })
		checkClean(t, tt, sw)
	})

	t.Run("unavailable cache still saves settings", func(t *testing.T) {
		dir := t.TempDir()
		st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []account.Account{ac}}
		if err := st.Save(cfg); err != nil {
			t.Fatal(err)
		}
		a := newApp(st, cfg)
		a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		h := installTestWindows(t, a)
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		_, sw := openSettingsWindow(t, tt, h)
		cacheClick(t, sw, "存储与缓存")
		waitCacheUI(t, tt, sw, "usage unavailable", func() bool {
			p := a.CachePanels[ac.ID]
			return p != nil && p.Usage.Peek().Err == "本地缓存不可用"
		})
		cacheClick(t, sw, "正文缓存上限 · "+ac.Name)
		cacheClick(t, sw, "1 GiB")
		waitCacheUI(t, tt, sw, "saved without cache", func() bool {
			return a.Config.Peek().Accounts[0].CacheLimit == 1<<30 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.CachePanels[ac.ID].Note.Peek() == "已保存；本地缓存不可用，未清理正文"
		})
		if loaded, err := st.Load(); err != nil || loaded.Accounts[0].CacheLimit != 1<<30 {
			t.Fatalf("saved without cache: %+v %v", loaded, err)
		}
		waitCacheUI(t, tt, sw, "usage error stays visible", func() bool {
			return a.CachePanels[ac.ID].Usage.Peek().Err == "本地缓存不可用"
		})
		sw.Frame()
		joined := strings.Join(sw.Texts(), "\n")
		if !strings.Contains(joined, "已保存；本地缓存不可用，未清理正文") || !strings.Contains(joined, "用量不可读 · 本地缓存不可用") {
			t.Fatalf("status missing: %v", sw.Texts())
		}
		if a.Config.Peek().Accounts[0].CacheLimit != 1<<30 {
			t.Fatalf("config not updated: %+v", a.Config.Peek().Accounts[0])
		}
		checkClean(t, tt, sw)
	})

	t.Run("usage read and trim failures are reported", func(t *testing.T) {
		dir := t.TempDir()
		st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []account.Account{ac}}
		if err := st.Save(cfg); err != nil {
			t.Fatal(err)
		}
		disk, err := storage.Open(filepath.Join(dir, "cache"), testutil.Keys)
		if err != nil {
			t.Fatal(err)
		}
		if err := disk.Close(); err != nil {
			t.Fatal(err)
		}
		a := newApp(st, cfg)
		a.disk = disk
		a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		h := installTestWindows(t, a)
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		defer a.stopSync()
		defer a.stopQueue()
		_, sw := openSettingsWindow(t, tt, h)
		cacheClick(t, sw, "存储与缓存")
		waitCacheUI(t, tt, sw, "usage read error", func() bool {
			p := a.CachePanels[ac.ID]
			return p != nil && p.Usage.Peek().Err != ""
		})
		sw.Frame()
		joined := strings.Join(sw.Texts(), "\n")
		if !strings.Contains(joined, "用量不可读 · ") || !strings.Contains(joined, a.CachePanels[ac.ID].Usage.Peek().Err) {
			t.Fatalf("usage failure not shown with cause: %v", sw.Texts())
		}
		// The configuration is still saved; only cleaning the unusable cache
		// fails, which must be stated separately from the saved settings.
		cacheClick(t, sw, "自动离线范围 · "+ac.Name)
		cacheClick(t, sw, "30 天")
		waitCacheUI(t, tt, sw, "saved with broken cache", func() bool {
			return a.Config.Peek().Accounts[0].OfflineWindow() == 30 && !a.cacheSaving && len(a.cacheQueue) == 0 && strings.HasPrefix(a.CachePanels[ac.ID].Note.Peek(), "已保存，但清理缓存失败 · ")
		})
		if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 30 {
			t.Fatalf("saved with broken cache: %+v %v", loaded, err)
		}
		sw.Frame()
		if !strings.Contains(strings.Join(sw.Texts(), "\n"), "已保存，但清理缓存失败 · ") {
			t.Fatalf("trim failure not shown: %v", sw.Texts())
		}
		if a.Config.Peek().Accounts[0].OfflineWindow() != 30 {
			t.Fatalf("config not updated despite failed trim: %+v", a.Config.Peek().Accounts[0])
		}
		checkClean(t, tt, sw)
	})
}
