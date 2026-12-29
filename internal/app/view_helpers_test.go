package app

import (
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/uitest"
)

func capture(t *testing.T, tt *ui.Tester, name string) {
	if os.Getenv("MAILVELL_RENDER") == "" {
		return
	}
	f, err := os.Create("build/" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

type fakeSecrets struct{ account.SecretStore }

func (fakeSecrets) Get(string) (string, error) { return "test", nil }

type testKeyring = testutil.Secrets

func waitUI(t *testing.T, tt *ui.Tester, what string, cond func() bool, extra ...*ui.Tester) {
	t.Helper()
	uitest.Wait(t, tt, what, cond, extra...)
}
func checkClean(t *testing.T, testers ...*ui.Tester) {
	t.Helper()
	uitest.CheckClean(t, testers...)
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
