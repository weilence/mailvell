package app

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

type savedMailboxRing struct{ testutil.Secrets }

func (r savedMailboxRing) MailboxKeys() ([]string, error) {
	return slices.Collect(maps.Keys(r.Secrets)), nil
}

func TestSavedMailboxPicker(t *testing.T) {
	ring := savedMailboxRing{testutil.Secrets{}}
	store := func() mc.Store {
		return mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: ring}
	}
	src := store()
	var cfg mc.Config
	for _, email := range []string{"a@163.com", "b@163.com"} {
		p, _ := account.LookupPreset(email)
		var err error
		cfg, err = src.PutAccount(cfg, account.Account{Email: email, Incoming: p.Incoming, Outgoing: p.Outgoing}, "in", "out")
		if err != nil {
			t.Fatal(err)
		}
	}
	dst := store()
	a := newApp(dst, mc.Config{})
	h := installTestWindows(t, a)
	main := ui.NewTester(func() { a.view(); a.suggestRecovery() }, 1080, 700)
	waitUI(t, main, "first launch suggestion", func() bool { return main.HasText("发现已保存的邮箱，选择添加") })
	if err := main.Click("跳过"); err != nil {
		t.Fatal(err)
	}
	if main.HasText("发现已保存的邮箱，选择添加") {
		t.Fatal("did not skip")
	}
	if err := main.Click("从已保存的邮箱添加"); err != nil {
		t.Fatal(err)
	}
	w := h.byTitle("Mailvell 账号管理").testerNow()
	click := func(label string) {
		t.Helper()
		if err := w.Click(label); err != nil {
			t.Fatal(err, w.Texts())
		}
	}

	waitUI(t, w, "saved accounts", func() bool { return w.HasText("b@163.com") }, main)
	w.Frame()
	click("a@163.com")
	capture(t, w, "saved-accounts")
	checkClean(t, w, main)
	click("加密配置迁移")
	click("导出加密配置")
	if !w.HasText("至少 12 个字符") {
		t.Fatal(w.Texts())
	}
	capture(t, w, "transfer-accounts")
	click("添加邮箱")
	click("从已保存的邮箱添加")
	waitUI(t, w, "reopen", func() bool { return w.HasText("a@163.com") })
	checkClean(t, w, main)
}
