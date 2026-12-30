package ui_test

import (
	"crypto/x509"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/app"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

type inboxSession struct {
	*app.Headless
	disk  *storage.Cache
	close func()
}

func loopbackClient(ac account.Account, roots *x509.CertPool) mc.Client {
	return mc.Client{Secrets: testutil.Secrets{account.AccountSecret(ac.ID): "test"}, Roots: roots}
}

func openInbox(t *testing.T, dir string, ac account.Account, client mc.Client, offline bool) (*inboxSession, *ui.Tester) {
	t.Helper()
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	a := app.NewHeadless(app.HeadlessOptions{
		Store:  mc.Store{Secrets: client.Secrets},
		Config: mc.Config{Accounts: []account.Account{ac}},
		Cache:  disk, Roots: client.Roots, DisableSync: offline,
	})
	tt := ui.NewTester(a.Start, 1200, 750)
	if writes := tt.OwnedWrites(); len(writes) != 0 {
		t.Errorf("startup wrote signals during rendering: %v", writes)
	}
	closeInbox := sync.OnceFunc(func() {
		defer tt.Close()
		a.Close()
		if err := disk.Close(); err != nil {
			t.Error(err)
		}
		uitest.CheckClean(t, tt)
	})
	t.Cleanup(closeInbox)
	return &inboxSession{Headless: a, disk: disk, close: closeInbox}, tt
}
