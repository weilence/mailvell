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
	"slices"
	"strings"
	"time"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

var errBlocked = errors.New("remote image blocked")

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	nat64       = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour   = netip.MustParsePrefix("2002::/16")
)

// Reject local destinations, including embedded IPv4 addresses. Other
// unicast ranges (including VPN mappings) follow the system routing table.
func allowedImageIP(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if nat64.Contains(ip) {
		raw := ip.As16()
		ip = netip.AddrFrom4([4]byte(raw[12:]))
	} else if sixToFour.Contains(ip) {
		raw := ip.As16()
		ip = netip.AddrFrom4([4]byte(raw[2:6]))
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !thisNetwork.Contains(ip)
}

// Resolve exactly once per connection. Even the proxy receives only the
// checked numeric destination. The HTTP Host and TLS server name stay intact.
func dialImage(ctx context.Context, address, proxy string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix("."+strings.TrimSuffix(strings.ToLower(host), "."), ".localhost") {
		return nil, errBlocked
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errBlocked
	}
	var targets []string
	for _, ip := range ips {
		if !allowedImageIP(ip) {
			return nil, errBlocked
		}
		targets = append(targets, net.JoinHostPort(ip.Unmap().String(), port))
	}
	return dialImageTargets(ctx, proxy, targets)
}

func dialImageTargets(ctx context.Context, proxy string, targets []string) (net.Conn, error) {
	var err error
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, target := range targets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var conn net.Conn
		if proxy != "" {
			conn, err = tunnel(ctx, &dialer, proxy, target)
		} else {
			conn, err = dialer.DialContext(ctx, "tcp", target)
		}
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

// Each hop is validated independently. A permitted tracker still makes
// the entire response ineligible for reuse across messages.
func (item *resource) request(ctx context.Context, raw string, access ImageAccess, first bool) (*http.Request, bool, error) {
	safe, ok := WebURL(raw)
	if !ok {
		return nil, false, errBlocked
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, safe, nil)
	if err != nil {
		return nil, false, errBlocked
	}
	if ip, err := netip.ParseAddr(req.URL.Hostname()); err == nil && !allowedImageIP(ip) {
		return nil, false, errBlocked
	}
	req.URL.Fragment, req.URL.RawFragment = "", ""
	target := req.URL.String()
	if reason := trackerReason(req.URL, item.card.pixels[target]); reason != "" {
		host := mc.TrackerHost(req.URL.Hostname())
		if access.Mode != mc.ImageAll && (!first || target != item.exception) && !slices.Contains(access.Hosts, host) {
			return nil, false, &trackerHit{target, host, reason}
		}

		return req, false, nil
	}
	return req, true, nil
}

func (s *Images) download(item *resource) (imageData, error) {
	ctx, raw := item.card.ctx, item.url
	if ctx.Err() != nil {
		return imageData{}, ctx.Err()
	}
	s.mu.Lock()
	access := item.card.access
	s.mu.Unlock()
	key := imageKey{scope: access.Scope}
	cacheable := key.scope != "" && item.exception == ""
	var limit int
	var until time.Time
	// Construct each hop from scratch. No cookie jar, automatic Referer,
	// credentials, or implicit redirect policy.
	for hop := 0; hop <= 4; hop++ {
		req, ordinary, err := item.request(ctx, raw, access, hop == 0)
		if err != nil {
			return imageData{}, err
		}
		cacheable = cacheable && ordinary
		if hop == 0 {
			key.url = req.URL.String()
			if cacheable {
				s.mu.Lock()
				image, hit := s.cache.get(key, time.Now())
				s.mu.Unlock()
				if hit {
					return image, nil
				}
			}
			// Cached reads never queue behind downloads.
			select {
			case s.slots <- struct{}{}:
				defer func() { <-s.slots }()
			case <-ctx.Done():
				return imageData{}, ctx.Err()
			}
			// Other images may have filled the card while this one waited.
			s.mu.Lock()
			limit = s.remaining(item.card)
			s.mu.Unlock()
			if limit <= 0 || ctx.Err() != nil {
				return imageData{}, errBlocked
			}
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 18*time.Second)
			defer cancel()
		}
		req = req.WithContext(context.WithValue(ctx, dialKey{}, dialRequest{req.URL.Scheme, ctx}))
		sent := time.Now()
		resp, err := s.transport.RoundTrip(req)
		if err != nil {
			return imageData{}, err
		}
		if cacheable {
			expires := imageExpiry(resp.Header, sent, time.Now())
			if expires.IsZero() {
				cacheable = false
			} else if until.IsZero() || expires.Before(until) {
				until = expires
			}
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
		image, err := readImage(resp, limit)
		if err == nil && cacheable {
			s.mu.Lock()
			if ctx.Err() == nil && len(image.data) <= s.remaining(item.card) && time.Now().Before(until) {
				s.cache.put(key, image, until)
			}
			s.mu.Unlock()
		}
		return image, err
	}
	return imageData{}, errBlocked
}

func readImage(resp *http.Response, limit int) (imageData, error) {
	if resp.StatusCode != 200 || resp.ContentLength > int64(limit) {
		return imageData{}, errBlocked
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(data) > limit {
		return imageData{}, errBlocked
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		if svg := svgImage(data); svg != nil {
			return imageData{svgMIME, svg}, nil
		}
		return imageData{}, errBlocked
	}
	if !validImage(cfg, kind) {
		return imageData{}, errBlocked
	}
	return imageData{"image/" + kind, data}, nil
}
