//go:build windows && reader_smoke

// Run with go run -tags reader_smoke ./tests/e2e/reader_webview.
// Uses only a synthetic inbox, an ephemeral WebView and loopback resources.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailhtml"
	view "github.com/weilence/mailvell/internal/ui"
)

func check(ok bool, args ...any) {
	if !ok {
		fmt.Println(args...)
		os.Exit(1)
	}
}

func main() {
	run()
	mailhtml.ExitAfterRun()
}

func run() {
	dir, err := os.MkdirTemp("", "mailvell-synthetic-")
	check(err == nil, err)
	defer os.RemoveAll(dir)
	for _, key := range []string{"APPDATA", "LOCALAPPDATA"} {
		check(os.Setenv(key, dir) == nil, key)
	}
	var completed atomic.Bool
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	var mu sync.Mutex
	count, active, peak, proxied := 0, 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			fmt.Println("denied CONNECT", r.Host)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		check(r.URL.Path == "/after-cookie" || r.URL.Path == "/a" || r.URL.Path == "/b" || r.URL.Path == "/bg", "unexpected request", r.URL.Path)
		check(r.Header.Get("Cookie") == "" && r.Referer() == "", "leaked headers")
		mu.Lock()
		count++
		if r.URL.IsAbs() {
			proxied++
		}
		active++
		peak = max(active, peak)
		mu.Unlock()
		time.Sleep(250 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Set-Cookie", "test=1; Path=/")
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/after-cookie", http.StatusFound)
			return
		}
		w.Write(pic.Bytes())
	}))
	defer server.Close()
	file := filepath.Join(dir, "local.png")
	check(os.WriteFile(file, pic.Bytes(), 0600) == nil, "fixture")
	localURL := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(file)}).String()
	raw := strings.ReplaceAll(`<html>
<head>
<meta http-equiv=refresh content="0;url=HOST/nav">
<base href="HOST/">
<link rel=stylesheet href="HOST/ext">
<style>@import url(HOST/css);@font-face{font-family:evil;src:url(HOST/font)}#hero.brand{color:rgb(12,34,56);background-image:url(HOST/bg);font-family:evil}</style>
</head>
<body onload="window.ran=true">
<script>window.ran=true;fetch('HOST/js')</script>
<iframe src="HOST/frame">
</iframe>
<object data="HOST/object">
</object>
<form action="HOST/form">
</form>
<p id=hero class=brand style="padding:7px">Synthetic</p>
<img id=cid src="cid:logo">
<img id=a src="HOST/a">
<img id=b src="HOST/b">
<img id=local src="LOCAL_FILE" srcset="LOCAL_FILE 1x">
<a target=_blank href="HOST/link">link</a>
</body>
</html>`, "HOST", server.URL)
	raw = strings.ReplaceAll(raw, "LOCAL_FILE", localURL)
	mygo.App.SetName("Mailvell V8 Synthetic")
	mygo.Theme.SetSource(view.ThemeSource(view.AppearanceDark))
	ac := mc.Account{ID: "test", Email: "test@example.org"}
	item := mc.Summary{UID: 1, Validity: 1, From: "Ada <ada@example.org>", To: ac.Email, Subject: "HTML smoke", Date: time.Now()}
	box := &view.Mailbox{Account: ac, Folder: "INBOX", Items: []mc.Summary{item}}
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	state := view.NewState(&cfg, box)
	state.Chosen.Set(box.Key(item))
	state.Message.Set(&mc.Message{Summary: item, Body: "Plain fallback", HTML: raw, InlineImages: map[string][]byte{"logo": pic.Bytes()}})
	var win *mygo.Window
	type mounted struct {
		web   *mygo.WebView
		host  *ui.Context
		allow bool
	}
	created := make(chan mounted, 8)
	v := view.NewView(state, view.Actions{CacheAvailable: func() bool { return true }, NewHTMLView: func(allow bool, p mc.ImageProxySettings) (*mygo.WebView, error) {
		web, e := mailhtml.NewView(win, allow, p)
		check(e == nil, "create", e)
		created <- mounted{web, ui.Current(), allow}
		return web, e
	}})
	mygo.App.WhenReady(func() {
		win = mygo.NewWindow(mygo.WindowOptions{Title: "Synthetic reader", Width: 1100, Height: 720, Hidden: true, Content: ui.View(v.Root)})
		go func() {
			time.AfterFunc(35*time.Second, func() { check(false, "smoke timeout") })
			for i, want := range []int{0, 4, 4, 8} {
				m := <-created
				check(m.allow == (i == 1 || i == 3), "wrong permission", i)
				var got any
				var err error
				for j := 0; j < 60; j++ {
					time.Sleep(150 * time.Millisecond)
					got, err = m.web.Page().Eval(`document.readyState==='complete' && !!document.querySelector('#hero') && JSON.stringify([getComputedStyle(hero).color,getComputedStyle(hero).padding,getComputedStyle(document.documentElement).backgroundColor,cid.naturalWidth,a.naturalWidth,b.naturalWidth,!window.ran,!document.querySelector('iframe,object,script,form,base,link'),!local.hasAttribute('src') && local.naturalWidth===0,document.querySelector('a').href])`)
					if err == nil && strings.Contains(fmt.Sprint(got), "mailvell-preview") {
						break
					}
				}
				width := 0
				if m.allow {
					width = 3
				}
				expected := fmt.Sprintf(`["rgb(12, 34, 56)","7px","rgb(24, 24, 27)",3,%d,%d,true,true,true,"https://mailvell-preview.invalid/link/0"]`, width, width)
				check(got == expected, "DOM", i, got, err)
				time.Sleep(300 * time.Millisecond)
				mu.Lock()
				fmt.Println("phase", i, "requests", count, "peak", peak, "proxied", proxied)
				if i == 3 {
					check(proxied == 4, "native proxy bypassed")
				}
				check(count == want && (i == 0 || peak >= 2), "request policy")
				mu.Unlock()
				if i == 3 {
					m.host.Post(func() { state.Message.Set(nil) })
					time.Sleep(time.Second)
					break
				}
				m.host.Post(func() {
					next := cfg
					if i == 2 {
						next.ImageProxy = &mc.ImageProxySettings{Mode: mc.ImageProxyManual, URL: server.URL}
					}
					if i == 0 || i == 2 {
						next.ImageSenders = []mc.ImageSender{{AccountID: ac.ID, Address: "ada@example.org"}}
					}
					state.Config.Set(&next)
				})
			}
			completed.Store(true)
			win.Close()
		}()
	})
	check(mygo.App.Run() == nil, "app failed")
	check(completed.Load(), "closed before completing smoke")
}
