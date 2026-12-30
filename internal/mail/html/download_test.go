package mailhtml

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func testDownload(t *testing.T, tr *http.Transport, raw string) (imageData, error) {
	s := &Images{transport: tr, slots: make(chan struct{}, 6)}
	return s.download(&resource{url: raw, card: &imageCard{ctx: t.Context()}})
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 5, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImageAddressPolicy(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:10.1.2.3", "169.254.169.254", "fc00::1", "fe80::1", "172.16.0.1", "172.31.255.255", "fd00::1", "::", "0.1.2.3", "255.255.255.255", "ff02::1", "::ffff:127.0.0.1", "192.168.1.1", "0.0.0.0", "224.1.2.3", "64:ff9b::a00:1", "2002:7f00:1::"} {
		if allowedImageIP(netip.MustParseAddr(s)) {
			t.Error("accepted", s)
		}
	}
	for _, s := range []string{"93.184.216.34", "2606:4700:4700::1111", "198.18.0.1", "198.19.255.254", "::ffff:198.18.0.77", "100.64.1.2", "2001:db8::1", "64:ff9b::c612:1", "2002:c612:1::", "172.32.0.1"} {
		if !allowedImageIP(netip.MustParseAddr(s)) {
			t.Error("rejected", s)
		}
	}
	if _, err := dialImage(t.Context(), "localhost:80", ""); err == nil {
		t.Fatal("accepted local DNS result")
	}
}

func TestImageTargetsMixedDNS(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("fd00::1"),
		netip.MustParseAddr("198.18.0.1"),
		netip.MustParseAddr("::ffff:127.0.0.1"),
		netip.MustParseAddr("2001:db8::1"),
		netip.MustParseAddr("10.0.0.1"),
	}
	if got := imageTargets(ips, "443"); !slices.Equal(got, []string{"198.18.0.1:443", "[2001:db8::1]:443"}) {
		t.Fatalf("unexpected connection targets: %v", got)
	}
	if got := imageTargets([]netip.Addr{ips[0], ips[2], ips[4]}, "443"); len(got) != 0 {
		t.Fatalf("accepted local targets: %v", got)
	}
	if _, err := dialImage(t.Context(), "[fd00::1]:443", ""); err != errBlocked {
		t.Fatalf("private-only result: %v", err)
	}
}

// Only the test transport can route the synthetic public hostname to loopback.
func fixtureTransport(t *testing.T, h http.HandlerFunc) *http.Transport {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tr := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "images.example:80" {
			t.Errorf("unexpected target %s", address)
			return nil, errBlocked
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}

func TestDownloadImage(t *testing.T) {
	pic := testPNG(t)
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("leaked headers")
		}
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Set-Cookie", "id=1")
			http.Redirect(w, r, "/ok", 302)
		case "/ok":
			w.Header().Set("Content-Type", "text/plain")
			w.Write(pic)
		case "/loop":
			http.Redirect(w, r, "/loop", 301)
		case "/local":
			http.Redirect(w, r, "http://127.0.0.1/img", 307)
		case "/user":
			http.Redirect(w, r, "http://user@images.example/ok", 303)
		case "/bad":
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "<svg/>")
		case "/huge":
			w.(http.Flusher).Flush()
			w.Write(make([]byte, maxImage+1))
		default:
			w.WriteHeader(404)
			w.Write(pic)
		}
	})
	d, err := testDownload(t, tr, "http://images.example/start")
	if err != nil || d.mime != "image/png" || !bytes.Equal(d.data, pic) {
		t.Fatalf("image %v", err)
	}
	for _, path := range []string{"/loop", "/local", "/user", "/bad", "/huge", "/missing"} {
		if _, err := testDownload(t, tr, "http://images.example"+path); err == nil {
			t.Error("accepted", path)
		}
	}
}

func TestImageProxyDenied(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "93.184.216.34:443" {
			t.Errorf("unexpected proxy request %v", r.Host)
		}
		w.WriteHeader(403)
	}))
	defer proxy.Close()
	tr := imageTransport(mc.ImageProxySettings{Mode: mc.ImageProxyManual, URL: proxy.URL})
	defer tr.CloseIdleConnections()
	if _, err := testDownload(t, tr, "https://93.184.216.34/a"); err == nil || !strings.Contains(err.Error(), errBlocked.Error()) {
		t.Fatalf("proxy error %v", err)
	}
}

// Capture CONNECT locally. No request should reach a real VPN or image server.
func TestImageFakeIPProxy(t *testing.T) {
	targets := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targets <- r.Host
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	tr := imageTransport(mc.ImageProxySettings{Mode: mc.ImageProxyManual, URL: proxy.URL})
	defer tr.CloseIdleConnections()
	for _, tc := range []struct{ raw, want string }{
		{"http://198.18.0.77:8080/a", "198.18.0.77:8080"},
		{"https://198.19.1.3/a", "198.19.1.3:443"},
		{"https://[fd00::1]/a", ""},
		{"http://127.0.0.1/a", ""},
		{"https://img.localhost./a", ""},
	} {
		if _, err := testDownload(t, tr, tc.raw); err == nil {
			t.Fatal("unexpected success")
		}
		var got string
		select {
		case got = <-targets:
		default:
		}
		if got != tc.want {
			t.Errorf("%s: CONNECT %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestImageReadLimit(t *testing.T) {
	for _, size := range []int64{1024, -1} {
		body := bytes.NewReader(make([]byte, 1024))
		resp := &http.Response{StatusCode: 200, ContentLength: size, Body: io.NopCloser(body)}
		_, err := readResourceBody(resp, 32)
		want := 0
		if size < 0 {
			want = 33 // One extra byte distinguishes overflow from EOF.
		}
		if err != errBlocked || 1024-body.Len() != want {
			t.Fatal(size, err, body.Len())
		}
	}
}

func TestImageProxyTriesNextAddress(t *testing.T) {
	const second = "198.18.0.77:443"
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != second {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	conn, err := dialImageTargets(t.Context(), proxy.Listener.Addr().String(), []string{"[2001:db8::1]:443", second})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}
