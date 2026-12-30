package mailhtml

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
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
	targets := imageTargets(ips, port)
	if len(targets) == 0 {
		return nil, errBlocked
	}
	return dialImageTargets(ctx, proxy, targets)
}

// A tunnel can return a usable IPv4 mapping alongside a private IPv6
// address. Only pass vetted numeric targets to the dialer, including retries.
func imageTargets(ips []netip.Addr, port string) []string {
	var targets []string
	for _, ip := range ips {
		if allowedImageIP(ip) {
			targets = append(targets, net.JoinHostPort(ip.Unmap().String(), port))
		}
	}
	return targets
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
		if item.kind != imageKind || access.Mode != mc.ImageAll && (!first || target != item.exception) && !slices.Contains(access.Hosts, host) {
			return nil, false, &trackerHit{target, host, reason}
		}

		return req, false, nil
	}
	return req, true, nil
}

func (s *Images) download(item *resource) (imageData, error) {
	ctx, cancel := context.WithTimeout(item.card.ctx, 18*time.Second)
	defer cancel()
	s.mu.Lock()
	access := item.card.access
	s.mu.Unlock()
	raw := item.url
	key := imageKey{scope: access.Scope}
	shareable := key.scope != "" && item.exception == ""
	cacheable := item.kind == imageKind && shareable
	var stale cachedImage
	var epoch uint64
	var chainUntil time.Time
	heuristic := true
	for hop := 0; hop <= 4; hop++ {
		req, ordinary, err := item.request(ctx, raw, access, hop == 0)
		if err != nil {
			return imageData{}, err
		}
		target := req.URL.String()
		shareable = shareable && ordinary
		cacheable = cacheable && shareable
		heuristic = heuristic && req.URL.RawQuery == "" && !req.URL.ForceQuery
		if hop == 0 && cacheable {
			key.url = target
			stale, epoch = s.lookup(ctx, key)
			if time.Now().Before(stale.meta.Until) {
				return stale.image, nil
			}
		}
		s.mu.Lock()
		limit := s.remaining(item.card)
		s.mu.Unlock()
		if limit <= 0 || ctx.Err() != nil {
			return imageData{}, errBlocked
		}
		switch item.kind {
		case styleKind:
			limit = min(limit, 256<<10)
		case fontKind:
			limit = min(limit, 2<<20)
		}
		k := hopKey{url: target, limit: limit, kind: item.kind}
		if shareable {
			k.scope = access.Scope
		}
		if cacheable && stale.meta.Target == sha256.Sum256([]byte(target)) {
			k.etag, k.modified = stale.meta.ETag, stale.meta.Modified
			if k.etag != "" {
				req.Header.Set("If-None-Match", k.etag)
			}
			if k.modified != "" {
				req.Header.Set("If-Modified-Since", k.modified)
			}
		}
		res, err := s.fetch(ctx, req, k)
		if err != nil {
			return imageData{}, err
		}
		switch res.status {
		case 301, 302, 303, 307, 308:
			loc, err := req.URL.Parse(res.header.Get("Location"))
			if err != nil || res.header.Get("Location") == "" || req.URL.Scheme == "https" && loc.Scheme != "https" {
				return imageData{}, errBlocked
			}
			until := imageExpiry(res.header, res.sent, res.received)
			if until.IsZero() {
				cacheable = false
			} else if chainUntil.IsZero() || until.Before(chainUntil) {
				chainUntil = until
			}
			raw = loc.String()
			continue
		case 304:
			if k.etag == "" && k.modified == "" {
				return imageData{}, errBlocked
			}
			res.header, err = stale.meta.merge304(res.header)
			if err != nil {
				return imageData{}, err
			}
		case 200:
		default:
			return imageData{}, errBlocked
		}
		if item.kind != imageKind {
			return s.external(item, req.URL, res)
		}
		image := stale.image
		if res.status == 200 {
			image, err = validateImage(res.data)
			if err != nil {
				return imageData{}, err
			}
		}
		if cacheable {
			meta, ok := responseMeta(res, target, heuristic && staticImage(req.URL))
			if !chainUntil.IsZero() && chainUntil.Before(meta.Until) {
				meta.Until = chainUntil
			}
			if ok {
				s.remember(ctx, cachedImage{key, image, meta}, epoch, true)
			} else if stale.image.data != nil {
				s.remember(ctx, cachedImage{key: key}, epoch, true)
			}
		} else if stale.image.data != nil {
			s.remember(ctx, cachedImage{key: key}, epoch, true)
		}
		return image, nil
	}
	return imageData{}, errBlocked
}

func readResourceBody(resp *http.Response, limit int) ([]byte, error) {
	if resp.StatusCode != 200 || resp.ContentLength > int64(limit) {
		return nil, errBlocked
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errBlocked
	}
	return data, nil
}

func validateImage(data []byte) (imageData, error) {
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
