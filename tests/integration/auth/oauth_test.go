package auth_test

import (
	"context"
	"testing"

	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestCancelBrowser(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "test")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := oauth.New(testutil.Secrets{}).Authorize(ctx, oauth.Google, oauth.Gmail, "test@example.org", func(string) error { cancel(); return nil })
	if err == nil {
		t.Fatal("accepted canceled grant")
	}
}
