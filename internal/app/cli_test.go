package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestCLIQuerySettings(t *testing.T) {
	st := mc.Store{Keys: testutil.Keys, Path: filepath.Join(t.TempDir(), "mailboxes.json"), Secrets: fakeSecrets{}}
	ac := account.Account{ID: "local", Email: "test@example.org"}
	cfg := mc.Config{Accounts: []account.Account{ac}}
	if err := st.Save(cfg); err != nil {
		t.Fatal(err)
	}
	a := newApp(st, cfg)
	a.Box.Set(&mailbox{Account: ac, Folder: "INBOX"})
	defer a.stopSync()
	h := installTestWindows(t, a)
	tt := ui.NewTester(a.view, 1280, 1000)
	defer tt.Close()
	_, sw := openSettingsWindow(t, tt, h)
	defer sw.Close()
	sw.Resize(1280, 1000)
	sw.Frame()
	cacheClick(t, sw, "邮件隐私")
	for _, step := range []struct {
		label         string
		enabled, read bool
	}{
		{"启用命令行访问", true, false}, {"允许查询 " + ac.Email, true, true}, {"停用命令行访问", false, false}, {"启用命令行访问", true, true}, {"撤销查询 " + ac.Email, true, false},
	} {
		cacheClick(t, sw, step.label)
		waitUI(t, sw, step.label, func() bool {
			c := a.Config.Peek()
			return !a.Locked.Peek() && c.CLIEnabled == step.enabled && c.AllowsQuery(ac) == step.read
		})
		saved, err := st.Load()
		if err != nil || saved.CLIEnabled != step.enabled || saved.AllowsQuery(ac) != step.read {
			t.Fatal(step, err)
		}
	}
	checkClean(t, tt, sw)
}
