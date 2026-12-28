package app

import (
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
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

type fakeSecrets struct{ mc.SecretStore }

func (fakeSecrets) Get(string) (string, error) { return "test", nil }

type testKeyring = testutil.Secrets

func waitUI(t *testing.T, tt *ui.Tester, what string, cond func() bool, extra ...*ui.Tester) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for !cond() {
		if time.Now().After(until) {
			t.Fatal(what, tt.Texts())
		}
		runtime.Gosched()
		tt.Frame()
		for _, other := range extra {
			other.Frame()
		}
	}
}

func checkClean(t *testing.T, testers ...*ui.Tester) {
	t.Helper()
	for _, tt := range testers {
		if u, s := tt.Untracked(), tt.StaticEffects(); len(u)+len(s) > 0 {
			t.Fatal(u, s)
		}
	}
}
