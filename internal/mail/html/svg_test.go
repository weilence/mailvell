package mailhtml

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

const svgLogo = `<svg xmlns="http://www.w3.org/2000/svg" width="84pt" height="28px" viewBox="0 0 112 28"><defs><path id="bar" d="M0 0h112v28H0Z"/></defs><use href="#bar"/></svg>`

func TestSVGValidation(t *testing.T) {
	const prolog = `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "https://example.org/svg.dtd"><!-- logo -->`
	if got := string(svgImage([]byte(prolog + svgLogo))); got != svgLogo {
		t.Fatal("lost vector data")
	}
	const start = `<svg xmlns="http://www.w3.org/2000/svg">`
	for _, raw := range []string{
		"<html></html>", "<svg/>", start, start + "<g></svg>", svgLogo + svgLogo, svgLogo + "extra",
		`<?xml-stylesheet href="https://example.org/a"?>` + svgLogo,
		`<!DOCTYPE svg [<!ENTITY x "test">]>` + svgLogo,
		start + `<script>run()</script></svg>`, start + `<g onload="run()"/></svg>`,
		start + `<foreignObject/></svg>`,
		start + `<a href="file:///logo"/></svg>`,

		strings.Replace(svgLogo, "84pt", "99999", 1), start + strings.Repeat("<g>", 65) + strings.Repeat("</g>", 65) + "</svg>",
		start + strings.Repeat("<g/>", 10000) + "</svg>", start + strings.Repeat(" ", 1<<20) + "</svg>",
	} {
		if svgImage([]byte(raw)) != nil || imageURL([]byte(raw)) != "" {
			t.Fatalf("accepted unsafe SVG (length %d)", len(raw))
		}
	}
	doc, err := Render(`<img src="cid:logo"><svg><script>run()</script></svg>`, map[string][]byte{"logo": []byte(svgLogo)}, false, false)
	if err != nil || !doc.Embedded["logo"] || !strings.Contains(doc.HTML, "data:image/svg+xml;base64,") || strings.Contains(doc.HTML, "<svg") {
		t.Fatal("CID image context", err)
	}
}

func TestSVGProtocol(t *testing.T) {
	var calls atomic.Int32
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	defer s.Close()
	s.transport = fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", svgMIME)
		if r.URL.Path == "/unsafe.svg" {
			w.Write([]byte("<html><script>run()</script></html>"))
			return
		}
		w.Write([]byte(svgLogo))
	})
	grant := s.Select(1, map[int]ImageAccess{1: {Mode: mc.ImageSmart}})[1]
	s.Replace(1, grant, map[string]ImageResource{
		"logo":    {URL: "http://images.example/logo"},
		"unsafe":  {URL: "http://images.example/unsafe.svg"},
		"tracker": {URL: "http://images.example/pixel.svg", HiddenPixel: true},
	})
	s.Show(1)
	get := func(key, dest string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "mailvell-resource://localhost/"+key, nil)
		r.Header.Set("Sec-Fetch-Dest", dest)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if get("logo", "document").Code != 404 || get("tracker", "image").Code != 404 || calls.Load() != 0 {
		t.Fatal("forbidden download")
	}
	w := get("logo", "image")
	if w.Code != 200 || w.Body.String() != svgLogo || w.Header().Get("Content-Type") != svgMIME || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal("unexpected SVG response", w.Code, w.Header())
	}
	if get("unsafe", "image").Code != 404 || calls.Load() != 2 {
		t.Fatal("unexpected SVG requests")
	}
}

func TestSVGEmbeddedLayers(t *testing.T) {
	const start = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="100%" height="100%" viewBox="0 0 42 28">`
	payload := base64.StdEncoding.EncodeToString(testPNG(t))
	image := `<defs><image id="logo" xlink:href="data:image/png;base64,` + payload + `"/></defs><use xlink:href="#logo"/>`
	const path = `<path d="M0 0h10v10Z"/>`
	const end = "</svg>"
	for _, layer := range []string{
		"",
		`<image href="https://example.org/x"><title>external</title></image>`,
		`<image href="data:image/png;base64,invalid"/>`,
		`<image href="data:image/jpeg;base64,` + payload + `"/>`,
		`<image href="data:image/svg+xml;base64,PHN2Zy8+"/>`,
		`<use xlink:href="file:///logo"/><feImage href="https://example.org/x"/>`,
		`<animate attributeName="opacity"/><set attributeName="href" to="https://example.org/"/>`,
	} {
		raw := start + layer + image + layer + path + layer + end
		if got := string(svgImage([]byte(raw))); got != start+image+path+end {
			t.Fatalf("layer handling: %s", got)
		}
	}
}

func TestSVGReleasesDiscardedInput(t *testing.T) {
	const root = `<svg xmlns="http://www.w3.org/2000/svg"/>`
	data := []byte("<!--" + strings.Repeat("x", 512<<10) + "-->" + root)
	got := svgImage(data)
	clear(data)
	if !bytes.Equal(got, []byte(root)) {
		t.Fatal("SVG still aliases the discarded response")
	}
}
