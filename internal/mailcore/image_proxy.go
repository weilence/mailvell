package mailcore

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
)

const (
	ImageProxySystem = "system"
	ImageProxyManual = "manual"
)

// ImageProxySettings controls remote image requests only. Mail transfers use
// their existing IMAP/SMTP networking. Credentials are not stored here.
type ImageProxySettings struct {
	Mode string
	URL  string
}

func (c Config) EffectiveImageProxy() ImageProxySettings {
	if c.ImageProxy == nil || c.ImageProxy.Mode == "" {
		return ImageProxySettings{Mode: ImageProxySystem}
	}
	return *c.ImageProxy
}

func (p ImageProxySettings) Validate() error {
	switch p.Mode {
	case ImageProxySystem:
		return nil
	case ImageProxyManual:
		u, err := url.Parse(strings.TrimSpace(p.URL))
		if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(p.URL, "#") {
			return errors.New("仅支持 HTTP 代理，例如 http://127.0.0.1:7897")
		}
		target, err := netip.ParseAddrPort(u.Host)
		if err != nil || target.Port() == 0 || target.Addr().Zone() != "" {
			return errors.New("请填写代理 IP 和端口")
		}
		return nil
	default:
		return errors.New("无效的代理模式")
	}
}

func (s Store) PutImageProxy(c Config, p ImageProxySettings) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if err := p.Validate(); err != nil {
		return c, err
	}
	p.URL = strings.TrimSpace(p.URL)
	if p.Mode != ImageProxyManual {
		p.URL = ""
	}
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		next = latest
	}
	if p.Mode == ImageProxySystem {
		next.ImageProxy = nil
	} else {
		next.ImageProxy = &p
	}
	if err := s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}
