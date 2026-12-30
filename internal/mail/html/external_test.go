package mailhtml

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"golang.org/x/image/font/gofont/goregular"
)

func TestSeparateResourcePermissions(t *testing.T) {
	raw := `<link rel="stylesheet" href="//x.test/a" onload="fail()"><link rel="preload" href="https://x.test/b"><style>@import "https://x.test/c";@font-face{src:url(https://x.test/d)}div{background:url(https://x.test/e)}</style>`
	for _, ext := range []mc.ExternalResources{{}, {Styles: true}, {Fonts: true}, {Styles: true, Fonts: true}} {
		d, err := RenderWithResources(raw, nil, false, false, ext)
		if err != nil || strings.Contains(d.HTML, "fail()") || strings.Contains(d.HTML, "preload") {
			t.Fatal(err, d.HTML)
		}
		counts := map[resourceKind]int{}
		for _, r := range d.Resources {
			counts[r.kind]++
		}
		if (counts[styleKind] == 2) != ext.Styles || (counts[fontKind] == 1) != ext.Fonts || counts[imageKind] != 0 {
			t.Error(ext, counts)
		}
	}
	if _, err := validateFont("font/ttf", goregular.TTF); err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{[]byte("not a font"), []byte("wOF2invalid!"), testPNG(t)} {
		if _, err := validateFont("font/woff2", b); err == nil {
			t.Fatal("invalid font")
		}
	}
}

func TestStylesheetRedirectAndImageRetry(t *testing.T) {
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	defer s.Close()
	png := testPNG(t)
	s.transport = fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "/cdn/a.css", 302)
		case "/cdn/a.css":
			w.Header().Set("Content-Type", "text/css")
			w.Write([]byte(`@import 'b.css';`))
		case "/cdn/b.css":
			w.Header().Set("Content-Type", "text/css")
			w.Write([]byte(`div{background:url(icon.png)}`))
		case "/cdn/icon.png":
			w.Write(png)
		default:
			t.Error(r.URL.Path)
		}
	})
	grant := s.Select(1, map[int]ImageAccess{1: {Scope: "a", External: mc.ExternalResources{Styles: true}}})
	s.Replace(1, grant[1], map[string]ImageResource{"root": {kind: styleKind, URL: "http://images.example/a"}})
	s.Show(1)
	get := func(key, dest string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "mailvell-resource://localhost/"+key, nil)
		req.Header.Set("Sec-Fetch-Dest", dest)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}
	if get("root", "image").Code != 404 {
		t.Fatal("wrong destination accepted")
	}
	find := func(suffix string) string {
		for key, r := range s.resources {
			if strings.HasSuffix(r.url, suffix) {
				return key
			}
		}
		t.Fatal(suffix)
		return ""
	}
	root := get("root", "style")
	child := find("/cdn/b.css")
	if !strings.Contains(root.Body.String(), child) {
		t.Fatal(root)
	}
	sheet := get(child, "style")
	key := find("/cdn/icon.png")
	if !strings.Contains(sheet.Body.String(), key) {
		t.Fatal(sheet)
	}
	s.fail(s.cards[1], key, errBlocked)
	s.RetryFailed(1)
	updates := s.TrackerUpdates()
	if len(updates) != 1 || len(updates[0].Retry) != 3 {
		t.Fatal(updates)
	}
	if get(find("/cdn/icon.png"), "image").Code != 200 || !strings.Contains(get(find("/cdn/b.css"), "style").Body.String(), find("/cdn/icon.png")) {
		t.Fatal("retry lost URL")
	}
}
