package mailhtml

import (
	"bytes"
	"encoding/base64"
	"html"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func TestRenderStaticHTML(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	raw := "<html><head><script src='https://bad.test/script.js'></script><meta http-equiv='refresh' content='0;url=https://bad.test/'><style>@import 'https://bad.test/';</style></head><body>" +
		"<p onclick='steal()' style='color: red; background-image: url(https://bad.test/); font-weight:bold'>Hello <b>world</b></p>" +
		"<table><tr><td>Cell</td></tr></table><img src='cid:logo' onerror='steal()'><img src='https://example.org/pixel' alt='Logo'><img srcset='https://bad.test/pixel' src='file:///secret'>" +
		"<a href='javascript:steal()'>unsafe</a><a href='https://example.org/docs'>Docs</a>" +
		"<svg><script>steal()</script></svg><form action='https://bad.test/'><input name='password'></form><iframe src='https://bad.test/'></iframe></body></html>"
	doc, e := Render(raw, map[string][]byte{"logo": picture.Bytes()}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	for _, text := range []string{"script-src 'none'", "default-src 'none'", "img-src data:", "Hello <b>world</b>", "<table>", "color: red", "font-weight:bold", "data:image/png;base64,", "https://example.org/pixel", "href=\"https://mailvell-preview.invalid/link/0\""} {
		if !strings.Contains(html.UnescapeString(doc.HTML), text) {
			t.Errorf("missing %q", text)
		}
	}
	for _, text := range []string{"<script", "onclick", "onerror", "javascript:", "file:///secret", "<svg", "<iframe", "<form"} {
		if strings.Contains(doc.HTML, text) {
			t.Errorf("unsafe HTML contains %q", text)
		}
	}
	if doc.Links["https://mailvell-preview.invalid/link/0"] != "https://example.org/docs" {
		t.Fatal(doc.Links)
	}
	if !doc.Remote || !strings.Contains(doc.HTML, "img-src data:;") {
		t.Fatal("unexpected permission")
	}
	loaded, e := Render(raw, nil, true, false)
	if e != nil || !strings.Contains(loaded.HTML, "img-src data: http: https:;") || !strings.Contains(loaded.HTML, "https://example.org/pixel") {
		t.Fatal("native image missing", e)
	}
}

func TestPreviewNavigation(t *testing.T) {
	doc := "<p>Mail</p>"
	raw := "data:text/html;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte(doc))
	if !PreviewNavigation(raw, doc) || !PreviewNavigation("about:blank", doc) {
		t.Fatal("local document blocked")
	}
	for _, bad := range []string{"https://example.org", "file:///tmp/secret", raw + "x", "data:text/html;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>"))} {
		if PreviewNavigation(bad, doc) {
			t.Fatal("unexpected navigation allowed", bad)
		}
	}
}

func TestHTMLTheme(t *testing.T) {
	raw := "<p>Hello</p><a href='https://example.org'>Link</a><img src='https://example.org/image'>"
	light, err := Render(raw, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	dark, _ := Render(raw, nil, false, true)
	if !strings.Contains(dark.HTML, "color-scheme:dark;background:#18181b;color:#f4f4f5") || !strings.Contains(dark.HTML, "<p>Hello</p>") || !dark.Remote || len(dark.Links) != 1 {
		t.Fatal("theme change lost document content")
	}
	if dark.HTML == light.HTML {
		t.Fatal("theme switching should be reversible")
	}
}

func TestPreserveCascadeAndBlockActiveContent(t *testing.T) {
	raw := `<html lang="zh"><head><base href="https://bad.test"><link rel="stylesheet" href="https://bad.test/a"><style>@media screen{#mail.brand > p{background:url(https://example.org/p)}}</style></head><body id="mail" class="brand" style="color:navy"><p>Hi</p><a href="custom:cmd">x</a><a href="file:///secret">y</a></body></html>`
	doc, err := Render(raw, nil, false, true)
	if err != nil || !doc.Remote || len(doc.Links) != 0 {
		t.Fatal(err, doc.Links)
	}
	for _, part := range []string{`<html lang="zh">`, `<body id="mail" class="brand" style="color:navy">`, "@media screen{#mail.brand > p{background:url(https://example.org/p)}}"} {
		if !strings.Contains(doc.HTML, part) {
			t.Fatal("missing", part)
		}
	}
	if strings.Contains(doc.HTML, "bad.test") || strings.Index(doc.HTML, "Content-Security-Policy") > strings.Index(doc.HTML, "@media") {
		t.Fatal("unsafe head")
	}
}

func TestNavigationRequiresDocumentLinkAndGesture(t *testing.T) {
	doc, err := Render(`<a href="https://example.org/path?q=1&amp;b=2" target="_blank" ping="https://example.org/ping">open</a>`, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	const link = "https://mailvell-preview.invalid/link/0"
	for _, tc := range []struct {
		url              string
		gesture, blocked bool
		want             string
	}{
		{"about:blank", false, false, ""},
		{link, false, true, ""},
		{link, true, true, "https://example.org/path?q=1&b=2"},
		{"https://example.org/other", true, true, ""},
		{"file:///secret", true, true, ""},
		{"custom:cmd", true, true, ""},
	} {
		event := &mygo.NavigateEvent{URL: tc.url, UserInitiated: tc.gesture}
		if got := doc.Navigation(event); got != tc.want || event.DefaultPrevented() != tc.blocked {
			t.Errorf("%+v: %q, blocked %v", tc, got, event.DefaultPrevented())
		}
	}
}

func TestDarkThemeMailCanvas(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		light bool
	}{
		{`<body style="background:#fff">Hello`, true},
		{`<table bgcolor="#FFFFFF"><tr><td>Hello</td></tr></table>`, true},
		{`<style>.mail { background-color: #f7f8fa !important }</style><div class="mail">Hello</div>`, true},
		{`<div style="padding:2px; BACKGROUND: rgb(255, 255, 255)">Hello</div>`, true},
		{`<div style="background:white"><p style="color:navy">Hello</p></div>`, true},
		{`<div style="background:#000">Hello</div>`, false},
		{`<div style="background:#ffffff00">Hello</div>`, false},
		{`<a style="background:white;color:black">Hello</a>`, false},
	} {
		doc, err := Render(tc.raw, nil, false, true)
		if err != nil || strings.Contains(doc.HTML, "color-scheme:light") != tc.light || !strings.Contains(doc.HTML, "Hello") {
			t.Errorf("unexpected defaults for %s: %v", tc.raw, err)
		}
	}
}

func TestStageAuthorizedImages(t *testing.T) {
	raw := `<picture><source srcset="https://example.org/large 2x"><img data-mailvell-src="https://bad.test/forged" src="https://example.org/logo"></picture><table background="https://example.org/bg"></table>`
	for _, allow := range []bool{true, false} {
		doc, err := Render(raw, nil, allow, false)
		if err != nil || !doc.Remote || strings.Contains(doc.HTML, "forged") {
			t.Fatal("image policy", err)
		}
		for _, attr := range []string{"src", "srcset", "background"} {
			if strings.Contains(doc.HTML, " data-mailvell-"+attr+"=") != allow || strings.Contains(doc.HTML, " "+attr+"=") == allow {
				t.Fatal("incorrect image staging", attr, allow)
			}
		}
	}
}
