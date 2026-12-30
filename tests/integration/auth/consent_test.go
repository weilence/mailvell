package auth_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/oauthmock"
)

func TestGoogleProtocolSwitchDenied(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "synthetic")
	old := account.Account{ID: "one", Email: "user@example.org", Grant: oauth.Grant{Provider: oauth.Google, Protocol: account.Gmail, ID: "old"}}
	keys := testutil.Secrets{old.Grant.Key(): "original"}
	client := mc.Client{Secrets: keys, OAuth: oauth.New(keys)}
	cfg := mc.Config{Accounts: []account.Account{old}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	next, err := client.AuthorizeMailbox(ctx, mc.Store{Keys: testutil.Keys, Secrets: keys, Path: filepath.Join(t.TempDir(), "accounts.json")}, cfg, old, oauth.Google, account.IMAP, func(raw string) error {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("scope") != "https://mail.google.com/" {
			t.Fatal("incorrect IMAP consent scope")
		}
		_, err = oauthmock.Redirect(ctx, q.Get("redirect_uri"), url.Values{"state": {q.Get("state")}, "error": {"access_denied"}})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "未获得") || next.Accounts[0].Grant != old.Grant || keys[old.Grant.Key()] != "original" {
		t.Fatal("denial affected active credentials", err)
	}
}

// A denial must reach the account editor's caller without creating a partial
// mailbox or attempting token exchange, IMAP login or SMTP submission.
func TestDeniedConsent(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "synthetic")
	t.Setenv("MAILVELL_GOOGLE_CLIENT_SECRET", "synthetic")
	t.Setenv("MAILVELL_MICROSOFT_CLIENT_ID", "synthetic")
	for _, provider := range []oauth.Provider{oauth.Google, oauth.Outlook, oauth.Microsoft365} {
		t.Run(string(provider), func(t *testing.T) {
			keys := testutil.Secrets{}
			store := mc.Store{Keys: testutil.Keys, Secrets: keys, Path: filepath.Join(t.TempDir(), "mailboxes.json")}
			client := mc.Client{Secrets: keys, OAuth: oauth.New(keys)}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cfg, err := client.AuthorizeMailbox(ctx, store, mc.Config{}, account.Account{Email: "test@example.org"}, provider, provider.DefaultProtocol(), func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				code, err := oauthmock.Redirect(ctx, q.Get("redirect_uri"), url.Values{"error": {"access_denied"}, "state": {q.Get("state")}})
				if err != nil || code != http.StatusOK {
					t.Fatalf("callback failed: %d %v", code, err)
				}
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "未获得") {
				t.Fatal("denial not surfaced", err)
			}
			if _, statErr := os.Stat(store.Path); !os.IsNotExist(statErr) || len(cfg.Accounts) != 0 || len(keys) != 0 {
				t.Fatal("denied account persisted")
			}
		})
	}
}
