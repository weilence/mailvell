package drafts

import (
	"testing"
	"time"
)

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for " + what)
		var zero T
		return zero
	}
}
