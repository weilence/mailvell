package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func newLauncher(t *testing.T, ring vault.Keyring) *launcher {
	t.Helper()
	l := &launcher{root: profile.Profile{Config: filepath.Join(t.TempDir(), vault.Directory), Cache: filepath.Join(t.TempDir(), vault.Directory), Ring: ring}}
	t.Cleanup(func() {
		l.close()
	})
	return l
}

func TestProfileRoundTrip(t *testing.T) {
	l := newLauncher(t, testutil.Secrets{})
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	d, err := l.open(retryStartup, nil)
	must(err)
	if _, e := (&launcher{root: l.root}).open(retryStartup, nil); !errors.Is(e, errBusy) {
		t.Fatal("second instance admitted", e)
	}
	ctx := t.Context()
	ac := cacheTestAccount()
	grant := oauth.Grant{Provider: oauth.Google, ID: "grant"}
	alias := account.Identity{AccountID: ac.ID, ID: "alias"}
	cfg := mc.Config{Accounts: []account.Account{ac, {ID: "second", Grant: grant}}, Identities: []account.Identity{alias}}
	cfg.CLIEnabled = true
	cfg.CLIQuery = []mc.CLIGrant{mc.GrantFor(ac)}
	must(d.store.Secrets.Set(grant.Key(), "refresh"))
	must(d.store.Secrets.Set(alias.SecretKey(), "independent"))
	wantIn := "in-test"
	must(d.store.Save(cfg))
	must(d.store.Secrets.Set(ac.SecretKey(), "in-test"))
	must(d.store.Secrets.Set(ac.DefaultSender().SecretKey(), "out-test"))
	const marker = "syntheticmigration178"
	raw := rawPlainMessage("test", marker)
	s := mail.Summary{UID: 4, Validity: 9, Subject: "test"}
	seedCachedBody(t, d.disk, ac, "INBOX", s, raw)
	draft, err := d.disk.SaveDraft(ctx, storage.Draft{AccountID: ac.ID, Body: marker, Attachments: []mail.Attachment{{Data: raw}}})
	must(err)
	id, err := d.disk.QueueSent(ctx, ac, ac.DefaultSender(), raw)
	must(err)
	for _, file := range []string{"layout.json", "session.json"} {
		must(d.store.Keys.WriteFile(filepath.Join(d.profile.Config, file), []byte(marker)))
	}
	for _, plain := range []bool{true, false} {
		old := d.profile
		must(d.disk.Close())
		must(old.Request(d.store.Keys))
		if _, err = l.open(retryStartup, nil); !errors.Is(err, errMigration) {
			t.Fatal("no request", err)
		}
		d, err = l.open(migrateProfile, nil)
		must(err)
		if d.store.Keys.IsPlain() != plain || !old.Empty() {
			t.Fatal("mode or cleanup")
		}
		if len(d.cfg.Accounts) != 2 || d.cfg.Accounts[0].Email != ac.Email || string(d.session) != marker || string(d.layout) != marker {
			t.Fatal("config lost")
		}
		savedAc := d.cfg.Accounts[0]
		if !d.cfg.AllowsQuery(savedAc) || d.cfg.AllowsQuery(d.cfg.Accounts[1]) {
			t.Fatal("migration changed CLI authorization")
		}
		if v, e := d.store.Secrets.Get(savedAc.SecretKey()); e != nil || v != wantIn {
			t.Fatal("IMAP credential lost", e)
		}
		if v, e := d.store.Secrets.Get(savedAc.DefaultSender().SecretKey()); e != nil || v != "out-test" {
			t.Fatal("SMTP credential lost", e)
		}
		if v, e := d.store.Secrets.Get(d.cfg.Accounts[1].Grant.Key()); e != nil || v != "refresh" {
			t.Fatal("refresh token lost", e)
		}
		if v, e := d.store.Secrets.Get(d.cfg.Identities[0].SecretKey()); e != nil || v != "independent" {
			t.Fatal("alias lost", e)
		}
		if plain {
			wantIn = "changed"
			t.Setenv("MAILVELL_SECRET_IN", wantIn)
			must(d.store.Secrets.(*vault.FileSecrets).SetPassword(savedAc.SecretKey(), "env:MAILVELL_SECRET_IN"))
		}
		db, err := os.ReadFile(filepath.Join(d.profile.Cache, "mail.db"))
		must(err)
		if bytes.HasPrefix(db, []byte("SQLite format 3")) != plain {
			t.Fatal("database mode")
		}
		got, err := d.disk.Body(ctx, ac, "INBOX", s)
		must(err)
		if !bytes.Equal(got, raw) {
			t.Fatal("body changed")
		}
		hits, err := d.disk.Search(ctx, ac, "INBOX", marker, 10)
		must(err)
		if hits.Total != 1 {
			t.Fatal("search lost")
		}
		saved, err := d.disk.Draft(ctx, draft.ID)
		must(err)
		if saved.Body != marker || len(saved.Attachments) != 1 || !bytes.Equal(saved.Attachments[0].Data, raw) {
			t.Fatal("draft lost")
		}
		sent, err := d.disk.SentBytes(ctx, id, ac, ac.DefaultSender())
		must(err)
		if !bytes.Equal(sent, raw) {
			t.Fatal("sent copy lost")
		}
		must(d.disk.Close())
		d, err = l.open(retryStartup, nil)
		must(err)
		if d.store.Keys.IsPlain() != plain {
			t.Fatal("restart lost mode")
		}
	}
	must(d.disk.Close())
}

func TestFailedMigrationKeepsSource(t *testing.T) {
	l := newLauncher(t, testutil.Secrets{})
	d, err := l.open(retryStartup, nil)
	if err != nil {
		t.Fatal(err)
	}
	ac := cacheTestAccount()
	seedCachedBody(t, d.disk, ac, "INBOX", mail.Summary{UID: 1, Validity: 1}, rawPlainMessage("test", "broken"))
	draft, err := d.disk.SaveDraft(t.Context(), storage.Draft{AccountID: ac.ID, Body: "keep"})
	if err != nil {
		t.Fatal(err)
	}
	d.disk.Close()
	paths, _ := filepath.Glob(filepath.Join(d.profile.Cache, "messages", "*", "*", "*.eml.zst"))
	if len(paths) != 1 {
		t.Fatal("fixture missing")
	}
	if err = os.WriteFile(paths[0], []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = d.profile.Request(d.store.Keys); err != nil {
		t.Fatal(err)
	}
	var failure *migrationFailure
	if _, err = l.open(migrateProfile, nil); !errors.As(err, &failure) || !d.profile.Other().Empty() {
		t.Fatal("partial destination", err)
	}
	d, err = l.open(cancelMigration, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.disk.Close()
	if got, e := d.disk.Draft(t.Context(), draft.ID); e != nil || got.Body != "keep" {
		t.Fatal("source lost", e)
	}
}

type offlineRing struct{}

func (offlineRing) Get(string) (string, error) { return "", errors.New("offline") }
func (offlineRing) Set(string, string) error   { return errors.New("offline") }
func (offlineRing) Delete(string) error        { return errors.New("offline") }

func TestStartupPlainChoice(t *testing.T) {
	l := newLauncher(t, offlineRing{})
	_, err := l.open(retryStartup, nil)
	if !errors.Is(err, vault.ErrProvision) {
		t.Fatal(err)
	}
	var d *startupData
	w := startupWindow{open: l.open, done: func(result *startupData) { d = result }, exit: func() {}}
	tt := ui.NewTester(func() { w.render(err) }, 580, 355)
	defer tt.Close()
	cacheClick(t, tt, "详细信息")
	cacheClick(t, tt, "使用明文存储")
	cacheClick(t, tt, "取消")
	if !l.root.Empty() {
		t.Fatal("cancel wrote data")
	}
	cacheClick(t, tt, "使用明文存储")
	cacheClick(t, tt, "确认使用明文")
	waitUI(t, tt, "plaintext initial start", func() bool { return d != nil })
	checkClean(t, tt)
	if !d.store.Keys.IsPlain() {
		t.Fatal("not plain")
	}
	secrets := d.store.Secrets
	if err = secrets.Set("imap:test", "synthetic"); err != nil {
		t.Fatal(err)
	}
	if got, _ := secrets.Get("imap:test"); got != "synthetic" {
		t.Fatal("missing local login")
	}
	a := newApp(d.store, d.cfg)
	a.stopSync()
	a.syncs = nil
	a.disk = d.disk
	main := ui.NewTester(a.start, 1280, 800)
	waitUI(t, main, "plaintext warning", func() bool { return main.HasText("明文模式") })
	checkClean(t, main)
	main.Close()
	closeOfflineApp(a)
	d.disk.Close()
	d, err = l.open(retryStartup, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.disk.Close()
	if val, _ := d.store.Secrets.Get("imap:test"); val != "synthetic" {
		t.Fatal("credentials missing on restart")
	}
}

func TestLockedProfileDoesNotDowngrade(t *testing.T) {
	l := newLauncher(t, testutil.Secrets{})
	d, err := l.open(retryStartup, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.disk.Close()
	l.initialMode = "plain"
	l.root.Ring = offlineRing{}
	_, err = l.open(retryStartup, nil)
	if !errors.Is(err, vault.ErrLocked) || promptFor(err).plain {
		t.Fatal("unsafe fallback", err)
	}
	if _, err = l.open(choosePlain, nil); !errors.Is(err, vault.ErrLocked) {
		t.Fatal("downgraded")
	}
}

func TestInterruptedTransferRestarts(t *testing.T) {
	l := newLauncher(t, testutil.Secrets{})
	d, err := l.open(retryStartup, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, k := d.profile, d.store.Keys
	d.disk.Close()
	if err = p.Request(k); err != nil {
		t.Fatal(err)
	}
	id, err := p.Pending(k)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{p.Other().Config, p.Other().Cache} {
		if err = vault.Plain().WriteFile(filepath.Join(dir, "transfer-id"), []byte("staging-"+id)); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(p.Other().Cache, "mail.db"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	l.close()
	exclusive, e := l.root.Exclusive(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	err = p.Migrate(k, id, nil)
	exclusive.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after selecting the destination but before retiring the source.
	if p.Empty() {
		t.Fatal("source removed before commit")
	}
	d, err = l.open(retryStartup, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.disk.Close()
	if !d.store.Keys.IsPlain() || !p.Empty() {
		t.Fatal("did not complete cleanup")
	}
}

func TestStartupMigrationFailureCancel(t *testing.T) {
	l := newLauncher(t, offlineRing{})
	d, err := l.open(choosePlain, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.disk.Close()
	if err = d.profile.Request(d.store.Keys); err != nil {
		t.Fatal(err)
	}
	var opened *startupData
	w := startupWindow{open: l.open, done: func(d *startupData) { opened = d }, exit: func() {}}
	tt := ui.NewTester(func() { w.render(errMigration) }, 580, 355)
	defer tt.Close()
	waitUI(t, tt, "migration failure", func() bool { return tt.HasText("无法完成本地数据迁移") })
	cacheClick(t, tt, "详细信息")
	cacheClick(t, tt, "取消迁移并打开原数据")
	waitUI(t, tt, "return to source", func() bool { return opened != nil })
	defer opened.disk.Close()
	if !opened.store.Keys.IsPlain() {
		t.Fatal("wrong profile")
	}
	checkClean(t, tt)
}

func TestPlainStartupAndCredentialRollback(t *testing.T) {
	ring := testutil.Secrets{}
	l := newLauncher(t, nil)
	l.initialMode = "plain"
	d, err := l.open(retryStartup, nil)
	if err != nil || !d.profile.Plain() {
		t.Fatal("plain startup", err)
	}
	ac := cacheTestAccount()
	if err = d.store.Save(mc.Config{Accounts: []account.Account{ac}}); err != nil {
		t.Fatal(err)
	}
	if err = d.store.Secrets.Set(ac.SecretKey(), "keep"); err != nil {
		t.Fatal(err)
	}
	if err = d.disk.Close(); err != nil {
		t.Fatal(err)
	}
	if err = d.profile.Request(d.store.Keys); err != nil {
		t.Fatal(err)
	}
	l.root.Ring = ring
	var failure *migrationFailure
	if _, err = l.open(migrateProfile, nil); !errors.As(err, &failure) || len(ring) != 0 {
		t.Fatal("missing SMTP must roll back", err, len(ring))
	}
	d, err = l.open(cancelMigration, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.disk.Close()
	if v, e := d.store.Secrets.Get(ac.SecretKey()); e != nil || v != "keep" {
		t.Fatal("source credentials lost", e)
	}
}
