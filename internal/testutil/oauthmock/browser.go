// Package oauthmock simulates browser redirects without contacting a provider.
package oauthmock

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Redirect sends the supplied response only to a loopback callback. The
// authorization URL itself is never requested.
func Redirect(ctx context.Context, redirect string, query url.Values) (int, error) {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() == "" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		return 0, errors.New("expected local OAuth callback")
	}
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
