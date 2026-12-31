//go:build reader_smoke && (windows || darwin)

// Run with go run -tags reader_smoke ./tests/e2e/reader_webview.
// Uses only a synthetic inbox, an ephemeral WebView and loopback resources.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
	"golang.org/x/image/font/gofont/goregular"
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
	releaseImage := make(chan struct{})
	releaseTall := make(chan struct{})
	releaseInside := make(chan struct{})
	insideStarted := make(chan struct{}, 1)
	tallStarted := make(chan struct{}, 2)
	var tall bytes.Buffer
	png.Encode(&tall, image.NewRGBA(image.Rect(0, 0, 20, 400)))
	// A numeric example origin is only a CONNECT authority. The fake proxy
	// accepts exactly this target and always dials the local fixture instead.
	const fixtureHost = "93.184.216.34"
	const fixtureURL = "http://" + fixtureHost
	logo := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="42" height="28" viewBox="0 0 42 28"><defs><image id="mark" width="3" height="2" xlink:href="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pic.Bytes()) + `"/></defs><use xlink:href="#mark"/><image href="` + fixtureURL + `/must-not-load"/><style>.logo{fill:#2684ff}</style><path class="logo" d="M0 0H42V28H0Z"/></svg>`
	var tiles, fonts atomic.Int32
	var pixelRequests, retryRequests atomic.Int32
	var mu sync.Mutex
	count, active, peak := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			fmt.Println("denied CONNECT", r.Host)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/extra/theme.css":
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, `@import "child.css";@font-face{font-family:Probe;src:url(test.ttf) format("truetype")}#probe{font-family:Probe;background-image:url(tile.png)}`)
			return
		case "/extra/child.css":
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, "#probe{padding-left:37px}")
			return
		case "/extra/test.ttf":
			fonts.Add(1)
			w.Header().Set("Content-Type", "font/ttf")
			w.Write(goregular.TTF)
			return
		case "/extra/tile.png":
			tiles.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(pic.Bytes())
			return
		}
		if r.URL.Path == "/retry" {
			if retryRequests.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(pic.Bytes())
			return
		}
		if r.URL.Path == "/pixel" {
			pixelRequests.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(pic.Bytes())
			return
		}
		if r.URL.Path == "/inside" {
			insideStarted <- struct{}{}
			select {
			case <-releaseInside:
			case <-time.After(8 * time.Second):
				check(false, "inside image timed out")
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(tall.Bytes())
			return
		}
		if r.URL.Path == "/tall" {
			tallStarted <- struct{}{}
			select {
			case <-releaseTall:
			case <-time.After(6 * time.Second):
				check(false, "late image timed out")
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(tall.Bytes())
			return
		}
		check(r.URL.Path == "/after-cookie" || r.URL.Path == "/a" || r.URL.Path == "/b" || r.URL.Path == "/bg", "unexpected request", r.URL.Path)
		check(r.Header.Get("Cookie") == "" && r.Referer() == "", "leaked headers")
		mu.Lock()
		count++
		check(r.Host == fixtureHost, "wrong tunneled host")
		active++
		peak = max(active, peak)
		mu.Unlock()
		if r.URL.Path == "/a" {
			select {
			case <-releaseImage:
			case <-time.After(5 * time.Second):
				check(false, "test image was not released")
			}
		}
		time.Sleep(250 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=120")
		if r.URL.Path == "/b" {
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, logo)
			return
		}
		w.Header().Set("Set-Cookie", "test=1; Path=/")
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/after-cookie", http.StatusFound)
			return
		}
		w.Write(pic.Bytes())
	}))
	defer server.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check(r.Method == "CONNECT" && r.Host == fixtureHost+":80", "invalid tunnel")
		upstream, err := net.Dial("tcp", server.Listener.Addr().String())
		check(err == nil, err)
		defer upstream.Close()
		downstream, _, err := w.(http.Hijacker).Hijack()
		check(err == nil, err)
		defer downstream.Close()
		io.WriteString(downstream, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go io.Copy(upstream, downstream)
		io.Copy(downstream, upstream)
	}))
	defer proxy.Close()
	file := filepath.Join(dir, "local.png")
	check(os.WriteFile(file, pic.Bytes(), 0600) == nil, "fixture")
	localURL := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(file)}).String()
	raw := strings.ReplaceAll(`<html>
<head>
<meta http-equiv=refresh content="0;url=HOST/nav">
<base href="HOST/">
<link rel=stylesheet href="HOST/ext">
<style>@import url(HOST/css);@font-face{font-family:evil;src:url(HOST/font)}#hero.brand{min-height:640px;color:rgb(12,34,56);background-image:image-set("HOST/bg" 1x, url(HOST/bg?scale=2) 2x);font-family:evil}</style>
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
<div style="width:3px;height:2px;background:url(HOST/pixel?private=token)"></div>
<img id=pixel width=1 height=1 style="display:/**/none!important;display:block" src="HOST/pixel?private=token">
<img id=pixel2 hidden width=1 height=1 src="HOST/pixel?private=second">
<img id=recover width=3 height=2 src="HOST/retry?private=token">
<img id=cid src="cid:logo"><img id=vector width=3 height=2 src="cid:vector">
<img id=a width=3 height=2 src="HOST/a">
<img id=b width=3 height=2 src="HOST/b">
<img id=local src="LOCAL_FILE" srcset="LOCAL_FILE 1x">
<a target=_blank href="HOST/link">link</a>
</body>
</html>`, "HOST", fixtureURL)
	raw = strings.ReplaceAll(raw, "LOCAL_FILE", localURL)
	mygo.App.SetName("Mailvell Reader Synthetic")
	mygo.Theme.SetSource(view.ThemeSource(view.AppearanceDark))
	ac := account.Account{ID: "test", Email: "test@example.org"}
	item := mail.Summary{UID: 1, Validity: 1, From: "Ada <ada@example.org>", To: ac.Email, Subject: "HTML smoke", Date: time.Now()}
	box := &view.Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{item}}
	cfg := mc.Config{ImageProxy: &mc.ImageProxySettings{Mode: mc.ImageProxyManual, URL: proxy.URL}, Accounts: []account.Account{ac}}
	state := view.NewState(&cfg, box)
	state.Chosen.Set(box.Key(item))
	state.Message.Set(&mail.Message{Summary: item, Body: "Plain fallback", HTML: raw, InlineImages: map[string][]byte{"logo": pic.Bytes(), "vector": []byte(logo)}})
	type mounted struct {
		web  *mygo.WebView
		host *ui.Context
	}
	created := make(chan mounted, 8)
	threads := &view.Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{
		{UID: 5, Validity: 1, Seen: true, Subject: "A reply", Parent: "a"},
		{UID: 4, Validity: 1, Seen: true, Subject: "A first", Parent: "a"},
		{UID: 3, Validity: 1, Seen: true, Subject: "B reply", Parent: "b"},
		{UID: 2, Validity: 1, Seen: true, Subject: "B first", Parent: "b"},
	}}
	threadMail := func(r mail.Summary) *mail.Message {
		if r.UID >= 101 && r.UID <= 103 {
			return &mail.Message{Summary: r, Body: strings.Repeat(r.Subject+"\n", 60)}
		}
		if r.UID == 6 {
			return &mail.Message{Summary: r, RemoteImagesAllowed: true, HTML: `<style>header,button{display:none!important}body{color:red!important}</style><p>Before</p><img src="` + fixtureURL + `/tall">`}
		}
		wire := "Content-Type: text/html; charset=GBK\r\n\r\n<table bgcolor='#fff'><tr><td>\xd6\xd0\xce\xc4 " + r.Subject + "</td></tr></table>"
		msg, err := codec.DecodeMessage(r, []byte(wire))
		check(err == nil, "decode GBK", err)
		return &msg
	}
	saved := make(chan []mail.Attachment, 1)
	seen := make(chan uint32, 8)
	var opens atomic.Int32
	v := view.NewView(state, view.Actions{
		SelectionChanged: func(k, prev view.Key) {
			if k.UID == 101 && k.Folder == "Scrolled" {
				opens.Add(1)
			}
		},
		ThreadSeen: func(k view.Key) {
			if k.UID >= 101 && k.UID <= 103 {
				seen <- k.UID
			}
		}, SaveAttachments: func(files []mail.Attachment) { saved <- files }, LoadThread: func(_ context.Context, keys []view.Key, done func(view.Key, *mail.Message, error)) {
			for _, k := range keys {
				if i := state.Box.Peek().Find(k); i >= 0 {
					done(k, threadMail(state.Box.Peek().Items[i]), nil)
				}
			}
		}, CacheAvailable: func() bool { return true }, NewReaderView: func() (*mygo.WebView, error) {
			web, e := mailhtml.NewView()
			check(e == nil, "create", e)
			created <- mounted{web, ui.Current()}
			return web, e
		}})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "Synthetic reader", Width: 1100, Height: 720, Hidden: true, Frameless: view.CustomTitleBar, Content: ui.View(v.Root)})
		if view.CustomTitleBar {
			view.HideWindowBorder(win.NativeHandle())
		}

		go func() {
			time.AfterFunc(35*time.Second, func() { check(false, "smoke timeout") })
			// Hidden windows need a frame to place the native WebView. Discard
			// the capture and read its actual viewport from the synthetic page.
			layout := func() {
				_, err := win.CapturePage()
				check(err == nil, "layout", err)
				time.Sleep(120 * time.Millisecond)
			}
			m := <-created
			check(m.web.Window() == win, "wrong reader window")
			eval := func(code string) (any, error) {
				return m.web.Page().Eval("(() => {const f=document.querySelector('iframe');if(!f || !f.contentDocument)return false;const documentBody=f.contentDocument;return ((document,window,getComputedStyle)=>(" + code + "))(documentBody,f.contentWindow,f.contentWindow.getComputedStyle.bind(f.contentWindow))})()")
			}
			var before float64
			for i, want := range []int{0, 4, 4} {
				allow := i == 1
				layout()
				if i == 1 {
					// Sample before the delayed image responses can trigger a new measurement.
					layout()
					var pending any
					for attempt := 0; attempt < 100; attempt++ {
						pending, _ = eval(`document.querySelector('#hero') && !document.querySelector('#a').complete && window.innerHeight`)
						if h, ok := pending.(float64); ok && h > 0 {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
					h, ok := pending.(float64)
					check(ok && h == before, "preview resized while loading images", before, pending)
					close(releaseImage)
					fmt.Println("height during image load", h)
				}
				var got any
				var err error
				for j := 0; j < 60; j++ {
					time.Sleep(150 * time.Millisecond)
					got, err = eval(`document.readyState==='complete' && window.a?.complete && window.b?.complete && !document.querySelector('[data-mailvell-src]') && !!document.querySelector('#hero') && JSON.stringify([getComputedStyle(window.hero).color,getComputedStyle(window.hero).padding,getComputedStyle(document.documentElement).backgroundColor,window.cid.naturalWidth,window.vector.naturalWidth,window.a.naturalWidth,window.b.naturalWidth,!window.ran,!document.querySelector('iframe,object,script,form,base,link'),!window.local.hasAttribute('src') && window.local.naturalWidth===0,document.querySelector('a').href.replace(/#[1-9][0-9]*$/, '#card')])`)
					if err == nil && strings.Contains(fmt.Sprint(got), "mailvell-preview") {
						break
					}
				}
				width, vectorWidth := 0, 0
				if allow {
					width, vectorWidth = 3, 42
				}
				expected := fmt.Sprintf(`["rgb(12, 34, 56)","7px","rgb(24, 24, 27)",3,42,%d,%d,true,true,true,"https://mailvell-preview.invalid/link/0#card"]`, width, vectorWidth)
				check(got == expected, "DOM", i, got, err)
				target, err := eval(`document.querySelector("a").target`)
				expectedTarget := ""
				if runtime.GOOS == "darwin" {
					expectedTarget = "_top"
				}
				check(err == nil && target == expectedTarget, "unexpected link target", target, err)
				time.Sleep(300 * time.Millisecond)
				if i == 0 {
					layout()
					value, err := eval("window.innerHeight")
					before, _ = value.(float64)
					check(err == nil && before > 0, "initial height", value, err)
				}

				mu.Lock()
				fmt.Println("phase", i, "requests", count, "peak", peak)
				check(count == want && (i == 0 || peak >= 2), "request policy")
				mu.Unlock()
				if i == 1 {
					retry, err := m.web.Page().Eval(`(()=>{
 const p=document.querySelector(".image-failure");
 if(!p||p.firstChild.textContent!=="1 张图片加载失败")return false;
 p.querySelector("button").click();
 return true;
 })()`)
					check(err == nil && retry == true, "missing failure notice", retry, err)
					var recovered any
					for attempt := 0; attempt < 100; attempt++ {
						recovered, _ = eval(`document.querySelector("#recover").naturalWidth===3`)
						if recovered == true {
							break
						}
						time.Sleep(20 * time.Millisecond)
					}
					cleared, _ := m.web.Page().Eval(`!document.querySelector(".image-failure")`)
					check(recovered == true && cleared == true && retryRequests.Load() == 2 && pixelRequests.Load() == 0, "retry failed", recovered, cleared, retryRequests.Load())
					fmt.Println("smart mode retried only failed image")
					panel, err := m.web.Page().Eval(`(()=>{
 const p=document.querySelector(".trackers");
 if(!p||p.textContent!=="已拦截 2 张图片详情")return false;
 const details=p.querySelector("button");
 details.focus();
 details.click();
 const d=p.querySelector("dialog[open]");
 if(!d||d.querySelectorAll(".tracker-row").length!==1||!d.textContent.includes("2 张")||
    !d.textContent.includes("可能用于了解")||d.textContent.includes("显式隐藏")||
    d.textContent.includes("private")||!d.textContent.includes("阅读时间"))return false;
 const more=d.querySelector(".tracker-actions button:last-child");
 more.click();
 d.querySelector(".tracker-options button:last-child").click();
 const confirm=d.querySelector(".tracker-confirm");
 if(!confirm.textContent.includes("ada@example.org")||!confirm.textContent.includes("发件地址可能被冒用"))return false;
 confirm.querySelector("button").click();
 if(document.activeElement!==more)return false;
 d.querySelector("footer button:last-child").click();
 if(d.open||document.activeElement!==details)return false;
 // Exercise a separate snapshot without issuing synthetic grants to Go.
 const Card=Number(p.closest("article").dataset.card), original=p.items;
 const mock=[{ID:41,Domain:"github.com",Purpose:"同步站内通知已读状态",HasHelp:true},
             {ID:42,Domain:"github.com",Purpose:"可能用于统计"},
             {ID:43,Domain:"b.example",Purpose:"可能用于统计"}];
 const update=Blocked=>window.updateTrackers([{Card,Blocked}]);
 update(mock);
 details.click();
 const rows=p.querySelectorAll("dialog[open] .tracker-row");
 if(rows.length!==3||!rows[0].querySelector("p button")||rows[1].querySelector("p button")||
    rows[0].querySelector(".tracker-options"))return false;
 const log=console.log, sent=[];
 try {
   console.log=msg=>sent.push(msg);
   rows[0].querySelector(".tracker-actions button").click();
   if(sent.length!==1||sent[0]!=="mailvell:"+Card+":tracker:41")return false;
   sent.length=0;
   details.click();
   const bulk=p.querySelector("dialog[open]");
   update([...mock,{ID:44,Domain:"github.com",Purpose:"可能用于统计"}]);
   bulk.querySelector("footer button").click();
 } finally {console.log=log;}
 if(sent.join()!==[41,42,43].map(id=>"mailvell:"+Card+":tracker:"+id).join())return false;
 update(original);
 details.click();
 return !!p.querySelector("dialog[open]");
 })()`)
					check(err == nil && panel == true && pixelRequests.Load() == 0, "tracker details or cancellation", panel, err, pixelRequests.Load())
					if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" {
						layout()
						data, err := m.web.CapturePage()
						check(err == nil, "capture", err)
						check(os.WriteFile(filepath.Join(dir, "blocked-images.png"), data, 0600) == nil, "save dialog preview")
					}
					_, err = m.web.Page().Eval(`document.querySelector("dialog[open] .tracker-actions button").click()`)
					check(err == nil, err)
					for attempt := 0; attempt < 100; attempt++ {
						ok, _ := eval(`window.pixel.naturalWidth===3 && window.pixel2.naturalWidth===3`)
						if ok == true {
							break
						}
						time.Sleep(20 * time.Millisecond)
					}
					loaded, err := eval(`window.pixel.naturalWidth===3 && window.pixel2.naturalWidth===3`)
					check(err == nil && loaded == true && pixelRequests.Load() == 2, "grouped tracker exception", loaded, err, pixelRequests.Load())
					fmt.Println("grouped images loaded once each after explicit permission")
				} else {
					absent, err := m.web.Page().Eval(`!document.querySelector(".trackers")`)
					check(err == nil && absent == true && pixelRequests.Load() == int32(i), "unexpected tracking notice or request", i)
				}
				if i == 2 {
					break
				}
				m.host.Post(func() {
					next := cfg
					if i == 0 {
						next.ImageModes = map[string]string{ac.ID: mc.ImageSmart}
					}
					state.Config.Set(&next)
				})
			}
			// Leave the original conversation, then reopen its images with a new
			// card and grant. A redirect and a direct SVG should both be local.
			other := threads.Items[1]
			m.host.Post(func() {
				state.Message.Set(threadMail(other))
				state.Box.Set(threads)
				state.Chosen.Set(threads.Key(other))
			})
			layout()
			for attempt := 0; attempt < 80; attempt++ {
				if ok, _ := eval(`document.body.innerText.includes("A first")`); ok == true {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			left, _ := eval(`document.body.innerText.includes("A first")`)
			check(left == true, "did not switch away from cached mail")
			m.host.Post(func() {
				state.Box.Set(box)
				state.Chosen.Set(box.Key(item))
				state.Message.Set(&mail.Message{Summary: item, RemoteImagesAllowed: true, HTML: strings.ReplaceAll(`<img id="cachedPNG" src="HOST/a"><img id="cachedSVG" src="HOST/b">`, "HOST", fixtureURL)})
			})
			layout()
			var warm any
			for attempt := 0; attempt < 100; attempt++ {
				warm, _ = eval(`window.cachedPNG?.naturalWidth===3 && window.cachedSVG?.naturalWidth===42`)
				if warm == true {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			mu.Lock()
			check(warm == true && count == 4, "cached images missing or fetched again", warm, count)
			mu.Unlock()
			fmt.Println("reopened redirected PNG and SVG with zero extra requests")
			for _, full := range []bool{false, true} {
				m.host.Post(func() {
					next := cfg
					next.External = map[string]mc.ExternalResources{ac.ID: {Styles: true, Fonts: full}}
					state.Config.Set(&next)
					state.Message.Set(&mail.Message{Summary: item, RemoteImagesAllowed: full, HTML: `<link rel="stylesheet" href="` + fixtureURL + `/extra/theme.css"><p id="probe">Test</p>`})
				})
				layout()
				var probe any
				want := "37px/"
				if full {
					want += "loaded"
				}
				for n := 0; n < 120; n++ {
					probe, _ = eval(`window.probe && getComputedStyle(window.probe).paddingLeft+"/"+[...document.fonts].filter(f=>f.status==="loaded").map(f=>f.status).join(",")`)
					notice, _ := m.web.Page().Eval(`!!document.querySelector(".resource-notice button")`)
					if probe == want && notice == !full && (!full || tiles.Load() > 0) {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}
				notice, _ := m.web.Page().Eval(`!!document.querySelector(".resource-notice button")`)
				check(probe == want && notice == !full && (fonts.Load() > 0) == full && (tiles.Load() > 0) == full, "stylesheet dependencies", full, probe, fonts.Load(), tiles.Load())
			}
			fmt.Println("external CSS, relative import, image and font permissions passed")

			// Deliver the normal read after the thread preview. A second
			// copy must not destroy and recreate the displayed WebView.
			for _, index := range []int{1, 3, 1} {
				r := threads.Items[index]
				wantText := "中文 " + r.Subject
				m.host.Post(func() {
					state.Message.Set(threadMail(r))
					state.Config.Set(&cfg)
					state.Box.Set(threads)
					state.Chosen.Set(threads.Key(r))
				})

				layout()
				text, err := eval("document.body.innerText.trim()")
				for j := 0; j < 40 && (err != nil || text != wantText); j++ {
					time.Sleep(50 * time.Millisecond)
					text, err = eval("document.body.innerText.trim()")
				}
				check(err == nil && text == wantText, "wrong thread body", text, err)
				colors, err := eval(`[getComputedStyle(document.querySelector("table")).backgroundColor,getComputedStyle(document.querySelector("td")).color].join("/")`)
				check(err == nil && colors == "rgb(24, 24, 27)/rgb(244, 244, 245)", "mail contrast", colors, err)
				m.host.Post(func() { state.Message.Set(threadMail(r)) })
				layout()
				check(!m.web.IsDestroyed() && len(created) == 0, "duplicate thread mount", r.Subject)
				fmt.Println("stable thread body", r.Subject)
			}
			// Two conflicting styles and image policies in one reader, with the
			// selected message anchored below an unfinished image.
			older := mail.Summary{UID: 6, Validity: 1, Subject: "Earlier", MessageID: "mixed"}
			current := mail.Summary{UID: 7, Validity: 1, Subject: "Later", Parent: "mixed", From: "Sample <sample@example.org>"}
			mixed := &view.Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{current, older}}
			m.host.Post(func() {
				state.Box.Set(mixed)
				state.Chosen.Set(mixed.Key(current))
				state.Message.Set(&mail.Message{Summary: current, HTML: `<style>body{color:green!important;--ink:#2b2b2b}p{color:var(--ink)!important}</style><img src="` + fixtureURL + `/blocked"><p style="height:1200px">After<a style="background:#1464ca;color:white">Manage</a><span style="color:#eee;background:#222">Dark</span></p>`})
			})
			layout()
			select {
			case <-tallStarted:
			case <-time.After(3 * time.Second):
				check(false, "missing authorized image")
			}
			waitFor := func(expr string) {
				var result any
				var err error
				for i := 0; i < 60; i++ {
					result, err = m.web.Page().Eval(expr)
					if result == true {
						return
					}
					time.Sleep(50 * time.Millisecond)
				}
				check(false, "condition failed", expr, result, err)
			}
			waitFor(`(() => {
     const fs=document.querySelectorAll('iframe');
     return fs.length===2 && fs[1].clientHeight>=1200 && fs[0].style.visibility==='visible'
      && getComputedStyle(document.querySelector('header')).display==='flex'
      && fs[0].contentWindow.getComputedStyle(fs[0].contentDocument.body).color==='rgb(255, 0, 0)'
      && fs[1].contentWindow.getComputedStyle(fs[1].contentDocument.body).color==='rgb(0, 128, 0)'
      && document.querySelectorAll('.notice').length===1;
   })()`)
			waitFor(`(() => {
     const card=document.querySelector('article.selected'), frame=card.querySelector('iframe');
     const doc=frame.contentDocument, style=selector=>getComputedStyle(doc.querySelector(selector));
     const toggle=card.querySelector('.details .palette');
     if (!toggle || toggle.hidden || style('p').color!=='rgb(244, 244, 245)') return false;
     card.querySelector('.sub button').click();
     toggle.click();
     const light=style('html').backgroundColor==='rgb(255, 255, 255)' && style('p').color==='rgb(43, 43, 43)'
       && getComputedStyle(document.querySelector('iframe').contentDocument.documentElement).backgroundColor==='rgb(24, 24, 27)';
     toggle.click();
     card.querySelector('.sub button').click();
     return light && frame.contentDocument===doc && style('p').color==='rgb(244, 244, 245)'
       && style('a').color==='rgb(255, 255, 255)' && style('a').backgroundColor==='rgb(20, 100, 202)'
       && style('span').color==='rgb(238, 238, 238)' && toggle.textContent==='查看原始配色';
   })()`)
			waitFor(`innerWidth - document.querySelector('article.selected').getBoundingClientRect().right >= 18 && document.documentElement.scrollWidth <= innerWidth`)
			waitFor(`(window.dispatchEvent(new Event('wheel')),window.scrollBy(0,130),true)`)
			layout()
			waitFor(`(window.beforeTop=document.querySelector('.selected').getBoundingClientRect().top,window.beforeTop < -100)`)
			close(releaseTall)
			waitFor(`document.querySelector('iframe').clientHeight>=400 && Math.abs(document.querySelector('.selected').getBoundingClientRect().top-window.beforeTop)<2`)
			waitFor(`(document.querySelector('.selected .toggle').click(),true)`)
			waitFor(`document.querySelectorAll('iframe').length===1 && document.querySelector('.selected .content').hidden`)
			check(len(created) == 0, "additional WebView mounted")
			fmt.Println("isolated styles, permissions, stable scroll and card toggle")
			m.host.Post(func() {
				state.Box.Set(box)
				state.Chosen.Set(box.Key(item))
				state.Message.Set(&mail.Message{Summary: item, RemoteImagesAllowed: true, InlineImages: map[string][]byte{"logo": pic.Bytes()}, Attachments: []mail.Attachment{{Name: "logo.png", ContentID: "logo", Data: pic.Bytes()}, {Name: "report.txt"}}, HTML: `<img src="cid:logo"><img src="` + fixtureURL + `/inside"><p id="mark" style="height:1700px;background:#19d784">Paragraph</p>`})
			})
			layout()
			waitFor(`document.querySelector('iframe')?.contentDocument?.querySelector('#mark')!=null && document.querySelector('iframe').clientHeight>=1700`)
			waitFor(`(() => {
 const body = document.querySelector("article.selected .body");
 return body.querySelectorAll(".file").length===1 && body.firstElementChild.matches(".file-jump") && body.lastElementChild.textContent.includes("report.txt")
  && body.lastElementChild.matches(".attachments") && !!body.lastElementChild.previousElementSibling.querySelector("iframe") && !body.querySelector(".actions");
})()`)
			select {
			case <-insideStarted:
			case <-time.After(3 * time.Second):
				check(false, "missing delayed image")
			}
			// Sample the composited synthetic body while the HTTP response is
			// still blocked. A ready iframe alone can be invisible.
			framePNG, captureErr := m.web.CapturePage()
			check(captureErr == nil, "capture pending image", captureErr)
			pixels, decodeErr := png.Decode(bytes.NewReader(framePNG))
			check(decodeErr == nil, "decode pending image", decodeErr)
			visible := 0
			for y := 0; y < pixels.Bounds().Dy(); y += 8 {
				for x := 0; x < pixels.Bounds().Dx(); x += 8 {
					r, g, b, _ := pixels.At(x, y).RGBA()
					if r < 60<<8 && g > 185<<8 && b > 90<<8 && b < 165<<8 {
						visible++
					}
				}
			}
			check(visible > 100, "body was blank before image response", visible)
			fmt.Println("body painted before delayed image")
			waitFor(`innerWidth - document.querySelector('article.selected').getBoundingClientRect().right >= 18 && document.documentElement.scrollWidth <= innerWidth`)
			waitFor(`(window.dispatchEvent(new Event('wheel')),window.scrollBy(0,380),true)`)
			layout()
			waitFor(`(window.markTop=()=>{const f=document.querySelector('iframe');return f.getBoundingClientRect().top+f.contentDocument.getElementById('mark').getBoundingClientRect().top},window.original=window.markTop(),window.original < -120)`)
			close(releaseInside)
			waitFor(`document.querySelector('iframe').clientHeight>=2100 && Math.abs(window.markTop()-window.original)<2`)
			for j := range 12 {
				m.host.Post(func() {
					r := threads.Items[1+2*(j%2)]
					state.Box.Set(threads)
					state.Chosen.Set(threads.Key(r))
					state.Message.Set(threadMail(r))
				})
			}
			waitFor(`document.querySelector('iframe')?.contentDocument?.body?.innerText.trim()==="中文 B first" && document.querySelectorAll("iframe").length===1`)
			check(len(created) == 0, "rapid switch created a new browser")
			fmt.Println("stable paragraph and rapid selection")
			earlier := mail.Summary{UID: 8, Validity: 1, Seen: true, MessageID: "review", Subject: "设计评审", Preview: "上周讨论的两个问题已经解决。", From: "李明 <li@example.org>", To: ac.Email, Date: item.Date.Add(-time.Hour)}
			later := mail.Summary{UID: 9, Validity: 1, Parent: "review", Subject: "回复：设计评审", From: "陈晓 <chen@example.org>", To: ac.Email, Date: item.Date}
			sample := &view.Mailbox{Account: ac, Folder: "INBOX", Items: []mail.Summary{later, earlier}}
			m.host.Post(func() {
				state.Box.Set(sample)
				state.Chosen.Set(sample.Key(later))
				state.Message.Set(&mail.Message{Summary: later, Body: "大家好，\n\n评审时间改到周五下午三点。请查看附件里的最新设计稿。\n\n> 上周讨论的两个问题已经解决。", Attachments: []mail.Attachment{{Name: "设计稿.pdf", Data: []byte("example")}, {Name: "说明.txt"}, {Name: "示例.png"}, {Name: "notes.md"}}})
			})
			waitFor(`document.querySelectorAll('article').length===2 && document.querySelector('iframe')===null && !!document.querySelector('.plain > details')`)
			waitFor(`(document.querySelector('.plain > details > summary').click(),true)`)
			waitFor(`document.querySelector(".files").hidden && document.querySelector(".filebar").innerText.includes("4 个附件 · 7 B")`)
			waitFor(`(document.querySelector(".filebar button").click(),true)`)
			waitFor(`document.querySelectorAll(".file").length===4 && !document.querySelector(".files").hidden`)
			waitFor(`(document.querySelector(".filebar .save-all").click(),true)`)
			select {
			case files := <-saved:
				check(len(files) == 4 && files[0].Name == "设计稿.pdf", "wrong files")
			case <-time.After(2 * time.Second):
				check(false, "missing save all")
			}
			waitFor(`document.querySelector('.plain > details').open && document.querySelector('.file').innerText.includes("设计稿.pdf")`)
			if dir := os.Getenv("MAILVELL_READER_PREVIEW"); dir != "" {
				layout()
				data, err := m.web.CapturePage()
				check(err == nil, "capture", err)
				check(os.WriteFile(filepath.Join(dir, "conversation.png"), data, 0600) == nil, "save preview")
			}
			m.host.Post(func() { state.Chosen.Set(view.Key{}); state.Message.Set(nil) })
			layout()

			waitFor(`document.querySelectorAll('article').length===0`)
			checkFolderOpen(m.host, m.web.Page(), state, ac, layout, waitFor)
			measureReader(m.host, m.web, state, ac, waitFor)
			checkSingleDivider(m.web.Page())
			checkPageSwap(m.web.Page(), waitFor)
			waitFor(`window.renderConversation({Reset:true,Order:[50000],Selected:50000,Focus:50000,Scale:1,
 Resume:{ID:50000,Offset:415},Cards:[{ID:50000,Open:true,Name:"Sample",To:"Recipient",Date:"Today",
 Body:{HTML:"<p style='height:2400px'>Tall</p>"}}]})`)
			waitFor(`Math.abs(document.querySelector("article").getBoundingClientRect().top+415)<2`)
			waitFor(`(window.dispatchEvent(new WheelEvent("wheel")),window.scrollTo(0,130),true)`)
			waitFor(`Math.abs(scrollY-130)<2`)
			check(len(created) == 0 && !m.web.IsDestroyed(), "reader recreated on folder change")
			// Return from the direct DOM fixture to a new mailbox scope. Exercise
			// browser geometry and the Go bridge together, including a skipped card.
			scrollBox := &view.Mailbox{Account: ac, Folder: "Scrolled", Items: []mail.Summary{
				{UID: 103, Validity: 2, Subject: "Bottom", Parent: "scroll"},
				{UID: 102, Validity: 2, Subject: "Middle", Parent: "scroll"},
				{UID: 101, Validity: 2, Subject: "Top", MessageID: "scroll", Seen: true, To: ac.Email, Cc: "team@example.org"},
			}}
			first := scrollBox.Items[2]
			m.host.Post(func() {
				state.Box.Set(scrollBox)
				state.Chosen.Set(scrollBox.Key(first))
				state.Message.Set(threadMail(first))
			})
			layout()
			waitFor(`document.querySelectorAll("article .plain").length===3 && !document.querySelector(".staging")`)
			check(len(seen) == 0, "preloading changed unread status")
			waitFor(`(document.querySelector(".selected .sub button").click(),document.querySelector(".selected .details").innerText.includes("team@example.org"))`)
			// A hidden WKWebView can defer native scroll events until shown.
			// Scroll the actual viewport, then notify the same listener explicitly.
			waitFor(`(window.dispatchEvent(new WheelEvent("wheel")),window.scrollTo(0,document.body.scrollHeight),window.dispatchEvent(new Event("scroll")),scrollY>0)`)
			for _, uid := range []uint32{102, 103} {
				select {
				case got := <-seen:
					check(got == uid, "wrong viewed card", got)
				case <-time.After(3 * time.Second):
					check(false, "missing viewed card", uid)
				}
			}
			fmt.Println("expanded thread scroll reported middle and last messages")

			// Force one failed update. The replacement needs a complete snapshot.
			old := m.web
			waitFor(`(window.renderConversation=()=>false,true)`)
			m.host.Post(func() { state.Message.Set(&mail.Message{Summary: first, Body: "Recovered content"}) })
			select {
			case m = <-created:
			case <-time.After(4 * time.Second):
				check(false, "reader was not recreated")
			}
			layout()
			waitFor(`document.querySelectorAll("article .plain").length===3 && document.querySelector(".selected .plain")?.innerText==="Recovered content"`)
			waitFor(`scrollY>0 && Math.abs(scrollY+innerHeight-document.documentElement.scrollHeight)<3`)
			check(old.IsDestroyed() && len(created) == 0 && opens.Load() == 1 && len(seen) == 0, "incorrect reader recovery or duplicate read", opens.Load())
			fmt.Println("recovered WebView with full thread and current selection")
			completed.Store(true)
			win.Close()
		}()
	})
	check(mygo.App.Run() == nil, "app failed")
	check(completed.Load(), "closed before completing smoke")
}
