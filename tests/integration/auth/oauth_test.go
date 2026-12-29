package auth_test

import (
	"context"
	"testing"

	"github.com/weilence/mailvell/internal/mailauth"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestCancelBrowser(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "test")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := mailauth.New(testutil.Secrets{}).Authorize(ctx, mailauth.Google, mailauth.Gmail, "test@example.org", func(string) error { cancel(); return nil })
	if err == nil {
		t.Fatal("accepted canceled grant")
	}
}
