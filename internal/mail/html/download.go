package mailhtml

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

var errBlocked = errors.New("remote image blocked")

// IsGlobalUnicast also includes private, documentation and shared address
// space. Do not let a message choose a local service or transition gateway.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}
var global6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !global6.Contains(ip) {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// Resolve exactly once per connection. Even the proxy receives only the
// checked numeric destination. The HTTP Host and TLS server name stay intact.
func dialImage(ctx context.Context, address, proxy string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errBlocked
	}
	var targets []string
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, errBlocked
		}
		targets = append(targets, net.JoinHostPort(ip.Unmap().String(), port))
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, target := range targets {
		if proxy != "" {
			return tunnel(ctx, &dialer, proxy, target)
		}
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, "tcp", target)
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}

func tunnel(ctx context.Context, d *net.Dialer, proxy, target string) (net.Conn, error) {
	conn, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(6 * time.Second))
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target}
	if err = req.Write(conn); err == nil {
		var resp *http.Response
		resp, err = http.ReadResponse(bufio.NewReader(io.LimitReader(conn, 32<<10)), req)
		if err == nil && resp.StatusCode == 200 && stop() {
			conn.SetDeadline(time.Time{})
			return conn, nil
		}
	}
	conn.Close()
	return nil, errBlocked
}

// The transport can detach dial attempts from the initiating request.
// Carry its deadline and cancellation through proxy lookup and DNS as well.
type dialRequest struct {
	scheme string
	ctx    context.Context
}
type dialKey struct{}

func imageTransport(p mc.ImageProxySettings) *http.Transport {
	return &http.Transport{
		MaxConnsPerHost: 4, MaxIdleConns: 12, IdleConnTimeout: 30 * time.Second,
		TLSHandshakeTimeout: 6 * time.Second, MaxResponseHeaderBytes: 64 << 10,
		DisableCompression: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			request, ok := ctx.Value(dialKey{}).(dialRequest)
			if !ok || p.Validate() != nil {
				return nil, errBlocked
			}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			stop := context.AfterFunc(request.ctx, cancel)
			defer stop()
			if request.ctx.Err() != nil {
				return nil, errBlocked
			}
			var proxy string
			if p.Mode == mc.ImageProxyManual {
				u, _ := url.Parse(strings.TrimSpace(p.URL))
				proxy = u.Host
			} else {
				var err error
				proxy, err = systemProxy(ctx, request.scheme, address)
				if err != nil {
					return nil, errBlocked
				}
			}
			return dialImage(ctx, address, proxy)
		},
	}
}

type imageData struct {
	mime string
	data []byte
}

func download(ctx context.Context, tr http.RoundTripper, raw string) (imageData, error) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	// Construct each hop from scratch. No cookie jar, automatic Referer,
	// credentials, or implicit redirect policy.
	for hop := 0; hop <= 4; hop++ {
		safe, ok := WebURL(raw)
		if !ok {
			return imageData{}, errBlocked
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, safe, nil)
		if err != nil {
			return imageData{}, errBlocked
		}
		if ip, err := netip.ParseAddr(req.URL.Hostname()); err == nil && !publicIP(ip) {
			return imageData{}, errBlocked
		}
		req = req.WithContext(context.WithValue(ctx, dialKey{}, dialRequest{req.URL.Scheme, ctx}))
		resp, err := tr.RoundTrip(req)
		if err != nil {
			return imageData{}, err
		}
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			resp.Body.Close()
			loc, err := req.URL.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" || req.URL.Scheme == "https" && loc.Scheme != "https" {
				return imageData{}, errBlocked
			}
			raw = loc.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || resp.ContentLength > maxImage {
			return imageData{}, errBlocked
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxImage+1))
		if err != nil || len(data) > maxImage {
			return imageData{}, errBlocked
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || !validImage(cfg, kind) {
			return imageData{}, errBlocked
		}
		return imageData{"image/" + kind, data}, nil
	}
	return imageData{}, errBlocked
}
