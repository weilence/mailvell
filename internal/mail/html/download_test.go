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
	"strings"
	"testing"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 5, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPublicImageAddress(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:10.1.2.3", "169.254.169.254", "fc00::1", "fe80::1", "100.64.1.2", "192.168.1.1", "0.0.0.0", "224.1.2.3", "64:ff9b::a00:1", "2002:7f00:1::", "2001:db8::1"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Error("accepted", s)
		}
	}
	for _, s := range []string{"93.184.216.34", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(s)) {
			t.Error("rejected", s)
		}
	}
	if _, err := dialImage(t.Context(), "localhost:80", ""); err == nil {
		t.Fatal("accepted local DNS result")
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
	d, err := download(t.Context(), tr, "http://images.example/start")
	if err != nil || d.mime != "image/png" || !bytes.Equal(d.data, pic) {
		t.Fatalf("image %v", err)
	}
	for _, path := range []string{"/loop", "/local", "/user", "/bad", "/huge", "/missing"} {
		if _, err := download(t.Context(), tr, "http://images.example"+path); err == nil {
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
	if _, err := download(t.Context(), tr, "https://93.184.216.34/a"); err == nil || !strings.Contains(err.Error(), errBlocked.Error()) {
		t.Fatalf("proxy error %v", err)
	}
}
