package mailhtml

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var systemSettings struct {
	sync.Mutex
	expires time.Time
	values  map[string]string
}

func systemProxy(ctx context.Context, scheme, address string) (string, error) {
	systemSettings.Lock()
	defer systemSettings.Unlock()
	if time.Now().After(systemSettings.expires) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		data, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
		if err != nil || !strings.HasPrefix(string(data), "<dictionary>") {
			return "", errBlocked
		}
		values := map[string]string{}
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), " : ")
			if ok {
				values[k] = v
			}
		}
		systemSettings.values = values
		systemSettings.expires = time.Now().Add(5 * time.Second)
	}
	v := systemSettings.values
	if v["ProxyAutoConfigEnable"] == "1" || v["ProxyAutoDiscoveryEnable"] == "1" || v["SOCKSEnable"] == "1" {
		return "", errBlocked
	}
	key := strings.ToUpper(scheme)
	if v[key+"Enable"] != "1" {
		return "", nil
	}
	if v[key+"Proxy"] == "" || v[key+"Port"] == "" {
		return "", errBlocked
	}
	return net.JoinHostPort(v[key+"Proxy"], v[key+"Port"]), nil
}
