package main

import (
	"bytes"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func cacheTestAccount() mc.Account {
	return mc.Account{
		ID: "work", Name: "工作邮箱", Email: "work@example.org",
		Incoming: mc.Endpoint{Host: "imap.work.example", Port: "993", Username: "work@example.org", Security: "TLS"},
		Outgoing: mc.Endpoint{Host: "smtp.work.example", Port: "465", Username: "work@example.org", Security: "TLS"},
	}
}

func seedCachedBody(t *testing.T, disk *mailcache.Cache, ac mc.Account, folder string, s mc.Summary, raw []byte) {
	t.Helper()
	if err := disk.StorePage(t.Context(), ac, folder, mailcache.Page{Items: []mc.Summary{s}}, true); err != nil {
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
	raw, _, err := mc.BuildMessage(mc.Identity{Email: "sender@example.org"}, mc.Draft{
		To: "b@example.org", Subject: subject, Body: marker + " 正文",
		Attachments: []mc.Attachment{{Name: "payload.bin", Data: data}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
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
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: keys}
	work := cacheTestAccount()
	off := 0
	personal := work
	personal.ID, personal.Name, personal.Email = "personal", "个人邮箱", "personal@example.org"
	personal.Incoming.Username, personal.Outgoing.Username = personal.Email, personal.Email
	personal.OfflineDays = &off
	personal.CacheLimit = 2 << 30
	cfg := mc.Config{Accounts: []mc.Account{work, personal}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	// The default account omits absent cache fields; only the explicit
	// personal settings are serialized.
	if strings.Count(string(initial), `"OfflineDays"`) != 1 || strings.Count(string(initial), `"CacheLimit"`) != 1 {
		t.Fatalf("default cache fields serialized: %s", initial)
	}

	disk, err := mailcache.Open(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	sWork := mc.Summary{UID: 1, Validity: 1, Subject: "工作邮件"}
	sPersonal := mc.Summary{UID: 1, Validity: 1, Subject: "个人邮件"}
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
	a.box.Set(&mailbox{Account: work, Folder: "INBOX"})
	tt := ui.NewTester(a.view, 1280, 860)
	defer a.cancelCacheUsageReads()
	defer a.stopSync()
	defer a.stopQueue()
	cacheClick(t, tt, "设置")
	cacheClick(t, tt, "存储与缓存")
	waitUI(t, tt, "account usage loads", func() bool {
		pw, pp := a.cachePanels["work"], a.cachePanels["personal"]
		return pw != nil && pp != nil && pw.usage.Peek().checked && pp.usage.Peek().checked
	})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"存储与缓存", "工作邮箱", "个人邮箱", "自动离线范围", "正文缓存上限",
		"90 天", "5 GiB", "关闭", "2 GiB",
		"已缓存正文 " + formatCacheSize(usedWork) + " / 上限 5 GiB",
		"已缓存正文 " + formatCacheSize(usedPersonal) + " / 上限 2 GiB",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, tt.Texts())
		}
	}
	if a.cachePanels["work"].offline.Peek() != "90" || a.cachePanels["work"].limit.Peek() != limitKey(5<<30) ||
		a.cachePanels["personal"].offline.Peek() != "off" || a.cachePanels["personal"].limit.Peek() != limitKey(2<<30) {
		t.Fatalf("wrong initial selections: work=%s/%s personal=%s/%s",
			a.cachePanels["work"].offline.Peek(), a.cachePanels["work"].limit.Peek(),
			a.cachePanels["personal"].offline.Peek(), a.cachePanels["personal"].limit.Peek())
	}
	capture(t, tt, "settings-cache")

	// Changing one account saves immediately and leaves the other unchanged.
	cacheClick(t, tt, "自动离线范围 · 工作邮箱")
	cacheClick(t, tt, "关闭")
	waitUI(t, tt, "offline range saved", func() bool {
		ac := a.config.Peek().Accounts[0]
		return ac.OfflineDays != nil && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.cachePanels["work"].note.Peek() == "已保存"
	})
	if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 0 || loaded.Accounts[0].OfflineDays == nil {
		t.Fatalf("offline range not persisted: %+v %v", loaded, err)
	}
	cacheClick(t, tt, "正文缓存上限 · 工作邮箱")
	cacheClick(t, tt, "2 GiB")
	waitUI(t, tt, "cache limit saved", func() bool {
		ac := a.config.Peek().Accounts[0]
		return ac.CacheLimit == 2<<30 && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.cachePanels["work"].note.Peek() == "已保存"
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
	raw, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"OfflineDays": 0`) {
		t.Fatalf("explicit off missing from %s", raw)
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "保存失败") {
		t.Fatal(tt.Texts())
	}
	if len(keys) != 0 {
		t.Fatalf("cache settings wrote credentials: %v", keys)
	}
	checkClean(t, tt)

	// Rebuilding the app from disk restores the saved selections and usage.
	reopenCfg, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	reopened := newApp(st, reopenCfg)
	reopened.disk = disk
	reopened.box.Set(&mailbox{Account: reopenCfg.Accounts[0], Folder: "INBOX"})
	tt2 := ui.NewTester(reopened.view, 1280, 860)
	defer reopened.cancelCacheUsageReads()
	defer reopened.stopSync()
	defer reopened.stopQueue()
	defer reopened.stop()
	cacheClick(t, tt2, "设置")
	cacheClick(t, tt2, "存储与缓存")
	waitUI(t, tt2, "reopened usage loads", func() bool {
		pw, pp := reopened.cachePanels["work"], reopened.cachePanels["personal"]
		return pw != nil && pp != nil && pw.usage.Peek().checked && pp.usage.Peek().checked
	})
	tt2.Frame()
	if reopened.cachePanels["work"].offline.Peek() != "off" || reopened.cachePanels["work"].limit.Peek() != limitKey(2<<30) {
		t.Fatalf("reopened selections lost: %s/%s", reopened.cachePanels["work"].offline.Peek(), reopened.cachePanels["work"].limit.Peek())
	}
	joined = strings.Join(tt2.Texts(), "\n")
	if !strings.Contains(joined, "关闭") || !strings.Contains(joined, "已缓存正文 "+formatCacheSize(usedWork)+" / 上限 2 GiB") {
		t.Fatalf("reopened page did not use saved settings: %v", tt2.Texts())
	}

	// Editing the account through the existing form must preserve the new
	// cache fields while keeping the server settings and credentials intact.
	cacheClick(t, tt2, "工作邮箱")
	cacheClick(t, tt2, "编辑邮箱")
	if !tt2.HasText("编辑邮箱") {
		t.Fatal(tt2.Texts())
	}
	cacheClick(t, tt2, "保存")
	waitUI(t, tt2, "account form saved", func() bool { return !reopened.locked.Peek() })
	waitUI(t, tt2, "back to settings", func() bool { return reopened.mode.Peek() == "设置" })
	edited, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if edited.Accounts[0].OfflineDays == nil || *edited.Accounts[0].OfflineDays != 0 || edited.Accounts[0].CacheLimit != 2<<30 {
		t.Fatalf("account edit lost cache settings: %+v", edited.Accounts[0])
	}
	if edited.Accounts[0].Incoming != work.Incoming || edited.Accounts[0].Outgoing != work.Outgoing {
		t.Fatalf("account edit changed server settings: %+v", edited.Accounts[0])
	}
	if len(keys) != 0 {
		t.Fatalf("editing an account with blank passwords wrote credentials: %v", keys)
	}
	checkClean(t, tt2)
}

func TestCacheSettingsPrefetchWindowAndManualCache(t *testing.T) {
	roots, addr, u := startOfflineIMAP(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapListStatus: {}}, "INBOX")
	appendOfflineMessage(t, u, "INBOX", "Project", "Local message")
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ac := mc.Account{
		ID: "local", Name: "Local", Email: "user@example.org",
		Incoming: mc.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
		Outgoing: mc.Endpoint{Host: "smtp.example.org", Port: "465", Username: "user@example.org", Security: "TLS"},
	}
	st := mc.Store{Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: fakeSecrets{}}
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	disk, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.client.Roots = roots
	a.disk = disk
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
		b := a.box.Peek()
		return b != nil && len(b.Items) == 1 && b.Items[0].Cached && tt.HasText("已加载 1 封    ·    可离线阅读 1 封")
	})

	// Turn off automatic offline fetching through the settings page.
	cacheClick(t, tt, "设置")
	cacheClick(t, tt, "存储与缓存")
	cacheClick(t, tt, "自动离线范围 · Local")
	cacheClick(t, tt, "关闭")
	waitUI(t, tt, "offline disabled", func() bool {
		ac := a.config.Peek().Accounts[0]
		return ac.OfflineDays != nil && ac.OfflineWindow() == 0 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.cachePanels["local"].note.Peek() == "已保存"
	})
	if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 0 || loaded.Accounts[0].OfflineDays == nil {
		t.Fatalf("offline range not persisted: %+v %v", loaded, err)
	}
	if a.cancelPrefetch != nil {
		t.Fatal("prefetch was not cancelled after disabling automatic offline")
	}
	cacheClick(t, tt, "完成")
	if a.mode.Peek() != "" {
		t.Fatal(a.mode.Peek())
	}

	// A new message in the current folder must not be fetched in the
	// background any more.
	appendOfflineMessage(t, u, "INBOX", "Second", "Second body")
	cacheClick(t, tt, "刷新")
	waitUI(t, tt, "new mail listed", func() bool {
		b := a.box.Peek()
		return b != nil && len(b.Items) == 2 && b.Items[0].Subject == "Second" && !b.Items[0].Cached
	})
	waitUI(t, tt, "sync completes", func() bool {
		b := a.box.Peek()
		return b != nil && len(b.Items) == 2 && tt.HasText("同步完成")
	})
	settle := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(settle) {
		runtime.Gosched()
		tt.Frame()
	}
	b := a.box.Peek()
	if b.Items[0].Cached || !b.Items[1].Cached || !tt.HasText("已加载 2 封    ·    可离线阅读 1 封") {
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
	waitUI(t, tt, "offline count updates", func() bool { return tt.HasText("已加载 2 封    ·    可离线阅读 2 封") })
	checkClean(t, tt)
}

func TestCacheSettingsLowerLimitEvictsAccountBodies(t *testing.T) {
	dir := t.TempDir()
	st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
	work := cacheTestAccount()
	personal := work
	personal.ID, personal.Name, personal.Email = "personal", "个人邮箱", "personal@example.org"
	personal.Incoming.Username, personal.Outgoing.Username = personal.Email, personal.Email
	cfg := mc.Config{Accounts: []mc.Account{work, personal}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	disk, err := mailcache.Open(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ctx := t.Context()
	var items []mc.Summary
	rawByUID := map[imap.UID][]byte{}
	for j := 0; j < 4; j++ {
		uid := imap.UID(j + 1)
		subject := fmt.Sprintf("大邮件 %d", j+1)
		items = append([]mc.Summary{{UID: uid, Validity: 9, Subject: subject}}, items...)
		rawByUID[uid] = largeCacheBody(t, int64(j+1), subject, "CommonNeedle")
	}
	if err := disk.StorePage(ctx, work, "INBOX", mailcache.Page{Items: items}, true); err != nil {
		t.Fatal(err)
	}
	for j := len(items) - 1; j >= 0; j-- {
		s := items[j]
		if err := disk.PutBody(ctx, work, "INBOX", s, rawByUID[s.UID]); err != nil {
			t.Fatal(err)
		}
	}
	sPersonal := mc.Summary{UID: 1, Validity: 1, Subject: "个人邮件"}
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
	a.box.Set(&mailbox{Account: work, Folder: "INBOX", Items: boxPage.Items})
	tt := ui.NewTester(a.view, 1280, 900)
	defer a.cancelCacheUsageReads()
	defer a.stopSync()
	defer a.stopQueue()
	cacheClick(t, tt, "设置")
	cacheClick(t, tt, "存储与缓存")
	waitUI(t, tt, "usage loads", func() bool {
		pw, pp := a.cachePanels["work"], a.cachePanels["personal"]
		return pw != nil && pp != nil && pw.usage.Peek().checked && pp.usage.Peek().checked
	})
	tt.Frame()
	if joined := strings.Join(tt.Texts(), "\n"); !strings.Contains(joined, "已缓存正文 "+formatCacheSize(before)+" / 上限 5 GiB") {
		t.Fatalf("initial usage missing: %v", tt.Texts())
	}

	// Lowering the limit for one account must trim that account immediately
	// and refresh both the usage text and the loaded list markers.
	cacheClick(t, tt, "正文缓存上限 · 工作邮箱")
	cacheClick(t, tt, "64 MiB")
	waitUI(t, tt, "lowered limit saved", func() bool {
		ac := a.config.Peek().Accounts[0]
		return ac.CacheLimit == 64<<20 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.cachePanels["work"].note.Peek() == "已保存"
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
	waitUI(t, tt, "usage updates in UI", func() bool {
		u := a.cachePanels["work"].usage.Peek()
		return u.checked && u.used == after && a.cachePanels["work"].limit.Peek() == limitKey(64<<20)
	})
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "已缓存正文 "+formatCacheSize(after)+" / 上限 64 MiB") {
		t.Fatalf("updated usage missing: %v", tt.Texts())
	}
	if strings.Contains(joined, formatCacheSize(before)+" / 上限 64 MiB") {
		t.Fatalf("stale usage still shown: %v", tt.Texts())
	}
	// Account B keeps its body, usage and cached markers.
	pageP, err := disk.Load(ctx, personal, "INBOX", 0, 10)
	if err != nil || len(pageP.Items) != 1 || !pageP.Items[0].Cached {
		t.Fatalf("personal body evicted: %+v %v", pageP.Items, err)
	}
	if got, err := disk.Body(ctx, personal, "INBOX", pageP.Items[0]); err != nil || !bytes.Equal(got, rawPersonal) {
		t.Fatalf("personal body changed: %v", err)
	}
	if u := a.cachePanels["personal"].usage.Peek(); !u.checked || u.used != personalBefore {
		t.Fatalf("personal usage changed: %+v want %d", u, personalBefore)
	}
	if !strings.Contains(joined, "已缓存正文 "+formatCacheSize(personalBefore)+" / 上限 5 GiB") {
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
	displayed := a.box.Peek()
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
	checkClean(t, tt)
}

func TestCacheSettingsFailuresAndUnavailableCache(t *testing.T) {
	t.Run("save failure rolls back and reports", func(t *testing.T) {
		dir := t.TempDir()
		badPath := filepath.Join(dir, "mailboxes.json")
		if err := os.MkdirAll(badPath, 0700); err != nil {
			t.Fatal(err)
		}
		st := mc.Store{Path: badPath, Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []mc.Account{ac}}
		a := newApp(st, cfg)
		a.box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		cacheClick(t, tt, "设置")
		cacheClick(t, tt, "存储与缓存")
		waitUI(t, tt, "usage unavailable", func() bool {
			p := a.cachePanels[ac.ID]
			return p != nil && p.usage.Peek().err == "本地缓存不可用"
		})
		tt.Frame()
		joined := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(joined, "用量不可读 · 本地缓存不可用") || !strings.Contains(joined, "设置仍可保存") {
			t.Fatalf("missing unavailable-cache notice: %v", tt.Texts())
		}
		cacheClick(t, tt, "自动离线范围 · "+ac.Name)
		cacheClick(t, tt, "7 天")
		waitUI(t, tt, "save failure reported", func() bool {
			return strings.HasPrefix(a.cachePanels[ac.ID].note.Peek(), "保存失败 · ")
		})
		tt.Frame()
		if a.cachePanels[ac.ID].offline.Peek() != "90" || a.config.Peek().Accounts[0].OfflineWindow() != 90 {
			t.Fatalf("failed save did not restore saved choice: %s %d", a.cachePanels[ac.ID].offline.Peek(), a.config.Peek().Accounts[0].OfflineWindow())
		}
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), "保存失败 · ") {
			t.Fatalf("save failure not shown: %v", tt.Texts())
		}
		waitUI(t, tt, "save idle", func() bool { return !a.cacheSaving && len(a.cacheQueue) == 0 })
		checkClean(t, tt)
	})

	t.Run("unavailable cache still saves settings", func(t *testing.T) {
		dir := t.TempDir()
		st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []mc.Account{ac}}
		if err := st.Save(cfg); err != nil {
			t.Fatal(err)
		}
		a := newApp(st, cfg)
		a.box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		cacheClick(t, tt, "设置")
		cacheClick(t, tt, "存储与缓存")
		waitUI(t, tt, "usage unavailable", func() bool {
			p := a.cachePanels[ac.ID]
			return p != nil && p.usage.Peek().err == "本地缓存不可用"
		})
		cacheClick(t, tt, "正文缓存上限 · "+ac.Name)
		cacheClick(t, tt, "1 GiB")
		waitUI(t, tt, "saved without cache", func() bool {
			return a.config.Peek().Accounts[0].CacheLimit == 1<<30 && !a.cacheSaving && len(a.cacheQueue) == 0 && a.cachePanels[ac.ID].note.Peek() == "已保存；本地缓存不可用，未清理正文"
		})
		if loaded, err := st.Load(); err != nil || loaded.Accounts[0].CacheLimit != 1<<30 {
			t.Fatalf("saved without cache: %+v %v", loaded, err)
		}
		waitUI(t, tt, "usage error stays visible", func() bool {
			return a.cachePanels[ac.ID].usage.Peek().err == "本地缓存不可用"
		})
		tt.Frame()
		joined := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(joined, "已保存；本地缓存不可用，未清理正文") || !strings.Contains(joined, "用量不可读 · 本地缓存不可用") {
			t.Fatalf("status missing: %v", tt.Texts())
		}
		if a.config.Peek().Accounts[0].CacheLimit != 1<<30 {
			t.Fatalf("config not updated: %+v", a.config.Peek().Accounts[0])
		}
		checkClean(t, tt)
	})

	t.Run("usage read and trim failures are reported", func(t *testing.T) {
		dir := t.TempDir()
		st := mc.Store{Path: filepath.Join(dir, "mailboxes.json"), Secrets: testKeyring{}}
		ac := cacheTestAccount()
		cfg := mc.Config{Accounts: []mc.Account{ac}}
		if err := st.Save(cfg); err != nil {
			t.Fatal(err)
		}
		disk, err := mailcache.Open(filepath.Join(dir, "cache"))
		if err != nil {
			t.Fatal(err)
		}
		if err := disk.Close(); err != nil {
			t.Fatal(err)
		}
		a := newApp(st, cfg)
		a.disk = disk
		a.box.Set(&mailbox{Account: ac, Folder: "INBOX"})
		tt := ui.NewTester(a.view, 1200, 820)
		defer a.cancelCacheUsageReads()
		defer a.stopSync()
		defer a.stopQueue()
		cacheClick(t, tt, "设置")
		cacheClick(t, tt, "存储与缓存")
		waitUI(t, tt, "usage read error", func() bool {
			p := a.cachePanels[ac.ID]
			return p != nil && p.usage.Peek().err != ""
		})
		tt.Frame()
		joined := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(joined, "用量不可读 · ") || !strings.Contains(joined, a.cachePanels[ac.ID].usage.Peek().err) {
			t.Fatalf("usage failure not shown with cause: %v", tt.Texts())
		}
		// The configuration is still saved; only cleaning the unusable cache
		// fails, which must be stated separately from the saved settings.
		cacheClick(t, tt, "自动离线范围 · "+ac.Name)
		cacheClick(t, tt, "30 天")
		waitUI(t, tt, "saved with broken cache", func() bool {
			return a.config.Peek().Accounts[0].OfflineWindow() == 30 && !a.cacheSaving && len(a.cacheQueue) == 0 && strings.HasPrefix(a.cachePanels[ac.ID].note.Peek(), "已保存，但清理缓存失败 · ")
		})
		if loaded, err := st.Load(); err != nil || loaded.Accounts[0].OfflineWindow() != 30 {
			t.Fatalf("saved with broken cache: %+v %v", loaded, err)
		}
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), "已保存，但清理缓存失败 · ") {
			t.Fatalf("trim failure not shown: %v", tt.Texts())
		}
		if a.config.Peek().Accounts[0].OfflineWindow() != 30 {
			t.Fatalf("config not updated despite failed trim: %+v", a.config.Peek().Accounts[0])
		}
		checkClean(t, tt)
	})
}

func TestPrefetchBatchUsesAccountOfflineWindow(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	mk := func(uid int, ageDays int, size int64, cached bool) mc.Summary {
		return mc.Summary{UID: imap.UID(uid), Date: now.AddDate(0, 0, -ageDays), Size: size, Cached: cached}
	}
	items := []mc.Summary{
		mk(1, 0, 1024, false),
		mk(2, 8, 1024, false),
		mk(3, 31, 1024, false),
		mk(4, 91, 1024, false),
		mk(5, 1, 1024, true),
		mk(6, 1, 6<<20, false),
	}
	uids := func(list []mc.Summary) []imap.UID {
		var out []imap.UID
		for _, s := range list {
			out = append(out, s.UID)
		}
		return out
	}
	for _, tc := range []struct {
		days int
		want []imap.UID
	}{
		{0, nil},
		{7, []imap.UID{1}},
		{30, []imap.UID{1, 2}},
		{90, []imap.UID{1, 2, 3}},
		{180, []imap.UID{1, 2, 3, 4}},
		{365, []imap.UID{1, 2, 3, 4}},
	} {
		got := prefetchBatch(items, tc.days, now)
		if !slices.Equal(uids(got), tc.want) {
			t.Fatalf("offline window %d picked %v, want %v", tc.days, uids(got), tc.want)
		}
	}
	// The fixed per-batch limits stay in place: at most 100 messages and
	// 25 MiB, with messages larger than 5 MiB left for on-demand download.
	many := make([]mc.Summary, 150)
	for i := range many {
		many[i] = mk(i+1, 0, 1024, false)
	}
	if got := prefetchBatch(many, 90, now); len(got) != 100 {
		t.Fatalf("batch limit: %d messages", len(got))
	}
	big := make([]mc.Summary, 6)
	for i := range big {
		big[i] = mk(i+1, 0, 5<<20, false)
	}
	if got := prefetchBatch(big, 90, now); len(got) != 5 {
		t.Fatalf("batch size limit: %d messages", len(got))
	}
}
