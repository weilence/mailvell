//go:build !darwin && !windows

package mailhtml

import (
	"context"
	"net/http"
	"net/url"
)

func systemProxy(ctx context.Context, scheme, address string) (string, error) {
	u, err := http.ProxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: scheme, Host: address}})
	if err != nil || u == nil {
		return "", err
	}
	if u.Scheme != "http" || u.User != nil || u.Host == "" {
		return "", errBlocked
	}
	return u.Host, nil
}
