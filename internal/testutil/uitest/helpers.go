package uitest

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func Wait(t *testing.T, tt *ui.Tester, what string, cond func() bool, extra ...*ui.Tester) {
	t.Helper()
	WaitLimit(t, tt, what, 4*time.Second, cond, extra...)
}

func WaitLimit(t *testing.T, tt *ui.Tester, what string, limit time.Duration, cond func() bool, extra ...*ui.Tester) {
	t.Helper()
	until := time.Now().Add(limit)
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

func CheckClean(t *testing.T, testers ...*ui.Tester) {
	t.Helper()
	for _, tt := range testers {
		if u, s := tt.Untracked(), tt.StaticEffects(); len(u)+len(s) > 0 {
			t.Fatal(u, s)
		}
	}
}
