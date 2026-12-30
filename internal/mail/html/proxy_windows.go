package mailhtml

import (
	"context"
	"net"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func systemProxy(ctx context.Context, scheme, address string) (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	if script, _, err := key.GetStringValue("AutoConfigURL"); script != "" || err != nil && err != registry.ErrNotExist {
		return "", errBlocked
	}
	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err == registry.ErrNotExist {
		return "", nil
	}
	if err != nil || enabled == 0 {
		return "", err
	}
	proxy, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return "", err
	}
	for _, entry := range strings.Split(proxy, ";") {
		proto, endpoint, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if !ok {
			endpoint = proto
		} else if !strings.EqualFold(proto, scheme) {
			continue
		}
		endpoint = strings.TrimPrefix(endpoint, "http://")
		host, port, err := net.SplitHostPort(endpoint)
		if err != nil || host == "" || port == "" {
			return "", errBlocked
		}
		return endpoint, nil
	}
	return "", errBlocked
}
