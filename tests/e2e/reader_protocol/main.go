//go:build reader_smoke && (windows || darwin)

// Native feasibility test only. The synthetic handler has exactly one upstream.
package main

import (
	"bytes"
	"fmt"
	"html"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mailhtml "github.com/weilence/mailvell/internal/mail/html"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func main() {
	run()
	mailhtml.ExitAfterRun()
}
func run() {
	time.AfterFunc(20*time.Second, func() { panic("protocol smoke timeout") })
	dir, err := os.MkdirTemp("", "mailvell-protocol-")
	must(err)
	defer os.RemoveAll(dir)
	for _, k := range []string{"APPDATA", "LOCALAPPDATA"} {
		must(os.Setenv(k, dir))
	}
	var pic bytes.Buffer
	must(png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 37, 23))))
	var calls, direct, denied atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/allowed" {
			direct.Add(1)
			w.WriteHeader(403)
			return
		}
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Write(pic.Bytes())
	}))
	defer server.Close()
	registered := map[string]bool{"/demo": true, "/background": true}
	for i := range 20 {
		registered["/sample"+strconv.Itoa(i)] = true
	}
	var owner atomic.Pointer[mygo.Page]
	client := server.Client()
	must(protocol.HandleFunc("mailvell-resource", func(w http.ResponseWriter, r *http.Request) {
		page := mygo.CallerPage(r.Context())
		if page == nil || page != owner.Load() || r.Method != "GET" || r.URL.Host != "localhost" || !registered[r.URL.Path] || r.URL.RawQuery != "" {
			denied.Add(1)
			http.Error(w, "denied", 403)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "GET", server.URL+"/allowed", nil)
		must(err)
		resp, err := client.Do(req)
		must(err)
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "image/png")
		_, err = io.Copy(w, resp.Body)
		must(err)
	}))
	origin := mailhtml.ImageOrigin()
	host, err := os.ReadFile("internal/ui/reader/index.html")
	must(err)
	outer := strings.ReplaceAll(string(host), "{{IMAGE_ORIGIN}}", origin)
	doc, err := mailhtml.Render(`<p>正文</p><img id="product"><img id="unknown"><img id="responsive"><img src="`+server.URL+`/direct"><div style="height:5px;background:url(`+server.URL+`/css)"></div>`, nil, false, false)
	must(err)
	inner := strings.Replace(doc.HTML, "img-src data:;", "img-src data: "+origin+";", 1)
	// The production reader reveals and sizes the frame after initial layout.
	outer = strings.Replace(outer, "</main>", `<iframe style="visibility:visible;height:300px" sandbox="allow-same-origin" srcdoc="`+html.EscapeString(inner)+`"></iframe></main>`, 1)
	ready := make(chan struct{})
	var passed atomic.Bool
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Hidden: true, Width: 640, Height: 480, Title: "Protocol smoke", Content: ui.View(func() {
			web, err := mailhtml.NewView()
			must(err)
			owner.Store(web.Page())
			ui.WebView(web).Style(style.Grow(1))
			ui.OnCleanup(web.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
				if e.UserInitiated || (!mailhtml.PreviewNavigation(e.URL, outer) && e.URL != "about:srcdoc") {
					e.PreventDefault()
				}
			}))
			web.Page().LoadHTML(outer, "")
			close(ready)
		})})
		go func() {
			_, err := win.CapturePage()
			must(err)
			<-ready
			page := owner.Load()
			wait := func(expr string) {
				for i := 0; i < 250; i++ {
					v, e := page.Eval(`(()=>{const d=document.querySelector('iframe')?.contentDocument;if(!d?.querySelector('p'))return false;const img=d.getElementById('product');return ` + expr + `})()`)
					if e == nil && v == true {
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
				panic(fmt.Sprintf("failed %s calls=%d direct=%d", expr, calls.Load(), direct.Load()))
			}
			wait(`(d.getElementById("unknown").src='` + origin + `/unregistered',img.src='` + origin + `/demo',true)`)
			for calls.Load() == 0 {
				time.Sleep(10 * time.Millisecond)
			}
			wait(`d.querySelector('p').offsetHeight>0 && !img.complete`)

			close(release)
			wait(`img.naturalWidth===37 && img.naturalHeight===23`)
			wait(`d.getElementById("unknown").complete && !d.getElementById("unknown").naturalWidth`)
			if denied.Load() != 1 || calls.Load() != 1 {
				panic("unregistered resource was not denied")
			}
			// Force layout so the hidden WebView resolves the new background.
			wait(`(d.querySelector("p").style.backgroundImage="url('` + origin + `/background')",d.querySelector("p").offsetHeight>0)`)
			for calls.Load() < 2 {
				time.Sleep(10 * time.Millisecond)
			}
			// A single srcset candidate takes precedence over the fallback src.
			wait(`(()=>{const el=d.getElementById("responsive");el.srcset="` + origin + `/demo 1x";el.src="` + origin + `/unused";return true})()`)
			wait(`d.getElementById("responsive").naturalWidth===37`)
			before := calls.Load()
			measure(page, origin)
			if calls.Load()-before != 20 || denied.Load() != 1 || direct.Load() != 0 {
				panic("unexpected network requests")
			}
			fmt.Println("text laid out before PNG; srcset and CSS reached protocol; unregistered ID denied; zero direct requests")
			passed.Store(true)
			win.Close()
		}()
	})
	must(mygo.App.Run())
	if !passed.Load() {
		panic("test closed early")
	}
}

func measure(page *mygo.Page, origin string) {
	// Include the native Eval round trips. Use distinct URLs to avoid the WebView cache.

	times := make([]time.Duration, 20)
	for i := range times {
		start := time.Now()
		_, err := page.Eval(fmt.Sprintf(`document.querySelector("iframe").contentDocument.getElementById("product").src="%s/sample%d"`, origin, i))
		must(err)
		for {
			ready, err := page.Eval(`(()=>{const img=document.querySelector("iframe").contentDocument.getElementById("product");return img.complete && img.naturalWidth===37})()`)
			must(err)
			if time.Since(start) > time.Second {
				panic("sample did not load")
			}
			if ready == true {
				break
			}
		}
		times[i] = time.Since(start)
	}
	slices.Sort(times)
	fmt.Println("37×23 PNG over loopback, warm WebView, 20 loads including Eval: P50", times[9], "P95", times[18])
}
