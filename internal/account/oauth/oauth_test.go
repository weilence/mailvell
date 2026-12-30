package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/oauthmock"
	"github.com/weilence/mailvell/internal/vault"
	"golang.org/x/oauth2"
)

func TestBrowserFlow(t *testing.T) {
	t.Setenv("MAILVELL_GOOGLE_CLIENT_ID", "synthetic")
	t.Setenv("MAILVELL_GOOGLE_CLIENT_SECRET", "desktop")
	t.Setenv("MAILVELL_MICROSOFT_CLIENT_ID", "synthetic")
	for _, p := range []Provider{Google, Outlook, Microsoft365} {
		t.Run(string(p), func(t *testing.T) {
			c, err := config(p, p.DefaultProtocol())
			if err != nil {
				t.Fatal(err)
			}
			var challenge, redirect string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("code") != "test-code" || r.FormValue("redirect_uri") != redirect || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge || r.FormValue("client_id") != "synthetic" {
					t.Error("incorrect PKCE exchange")
				}
				if (r.FormValue("client_secret") != "") != (p == Google) {
					t.Error("wrong desktop client authentication")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"access_token":"access","refresh_token":"renew","expires_in":3600}`)
			}))
			defer srv.Close()
			c.Endpoint.TokenURL = srv.URL
			m := New(testutil.Secrets{})
			m.config = func(Provider, Protocol) (oauth2.Config, error) { return c, nil }
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			tok, err := m.Authorize(ctx, p, p.DefaultProtocol(), "test@example.org", func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					return err
				}
				q := u.Query()
				challenge, redirect = q.Get("code_challenge"), q.Get("redirect_uri")
				if challenge == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || q.Get("login_hint") != "test@example.org" || q.Get("scope") != strings.Join(c.Scopes, " ") || q.Has("client_secret") {
					t.Fatal("incorrect authorization request")
				}
				if p == Google && q.Get("access_type") != "offline" {
					t.Fatal("missing offline access")
				}
				for _, state := range []string{"invalid", q.Get("state")} {
					status, err := oauthmock.Redirect(ctx, redirect, url.Values{"code": {"test-code"}, "state": {state}})
					if err != nil {
						return err
					}

					if (state == "invalid") != (status == http.StatusBadRequest) {
						t.Error("invalid state handling")
					}
				}
				return nil
			})
			if err != nil || tok.RefreshToken != "renew" {
				t.Fatal("authorization failed", err)
			}
		})
	}
}

func TestGrantRefresh(t *testing.T) {
	g := Grant{Provider: Outlook, ID: "test"}
	dir := t.TempDir()
	secrets := vault.NewFileSecrets(dir)
	if err := secrets.Set(g.Key(), "original"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			if r.FormValue("refresh_token") != "original" {
				t.Error("bad initial grant")
			}
			fmt.Fprint(w, `{"access_token":"access","refresh_token":"rotated","expires_in":3600}`)
			return
		}
		if r.FormValue("refresh_token") != "rotated" {
			t.Error("rotation was lost")
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"invalid_grant","error_description":"private provider detail"}`)
	}))
	defer server.Close()
	m := New(secrets)
	m.config = func(Provider, Protocol) (oauth2.Config, error) {
		return oauth2.Config{ClientID: "test", Endpoint: oauth2.Endpoint{TokenURL: server.URL, AuthStyle: oauth2.AuthStyleInParams}}, nil
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			token, err := m.Access(t.Context(), g)
			if err != nil || token != "access" {
				t.Error("shared access failed", err)
			}
		})
	}
	wg.Wait()
	raw, err := os.ReadFile(filepath.Join(dir, vault.CredentialsFile))
	if err != nil || strings.Contains(string(raw), "access") {
		t.Fatal("unexpected access token persistence", err)
	}
	secrets = vault.NewFileSecrets(dir)
	if got, e := secrets.Get(g.Key()); e != nil || calls.Load() != 1 || got != "rotated" {
		t.Fatal("expected one refresh and persisted rotation")
	}
	restarted := New(secrets)
	restarted.config = m.config
	if _, err := restarted.Access(t.Context(), g); !errors.Is(err, ErrReauthorize) || strings.Contains(err.Error(), "private") {
		t.Fatal("revocation must require authorization without leaking details")
	}
}

func TestInstallPublishesOnlyCommittedTokens(t *testing.T) {
	m := New(testutil.Secrets{})
	g := Grant{Provider: Google, ID: "new"}
	token := &oauth2.Token{AccessToken: "access", RefreshToken: "refresh", Expiry: time.Now().Add(time.Hour)}
	if err := m.Install(t.Context(), Grant{}, g, token, func(string) error { return errors.New("write failed") }); err == nil {
		t.Fatal("save failure lost")
	}
	if _, ok := m.slots.Load(g); ok {
		t.Fatal("uncommitted access token was cached")
	}
	if err := m.Install(t.Context(), Grant{}, g, token, func(secret string) error {
		if secret != "refresh" {
			t.Fatal("wrong keyring payload")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Access(t.Context(), g); err != nil || got != "access" {
		t.Fatal("fresh token not reused", err)
	}
}
