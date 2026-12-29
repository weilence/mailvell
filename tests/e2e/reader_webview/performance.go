//go:build reader_smoke && (windows || darwin)

package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/emersion/go-imap/v2"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

// Exercise the real bridge, DOM and frame layout without network or disk.
// Measure readiness rather than paint: hidden windows can suspend rAF.
func measureReader(host *ui.Context, web *mygo.WebView, state *view.State, ac mc.Account) {
	ready := make(chan time.Time, 1)
	page := web.Page()
	off := page.OnConsoleMessage(func(m mygo.ConsoleMessage) {
		if m.Text == "fixture:ready" {
			select {
			case ready <- time.Now():
			default:
			}
		}
	})
	defer off()
	const observe = `(() => {
   const root=document.getElementById('conversation');
   let last;
   window.fixtureObserver=new MutationObserver(()=>{
     const selected=root.querySelector('.selected');
     if (!selected || selected===last || !(selected.querySelector(".plain") || selected.querySelector("iframe")?.style.visibility==="visible")) return;
     last=selected;
     console.log('fixture:ready');
   });
   window.fixtureObserver.observe(root,{childList:true,attributes:true,subtree:true});
   return true;
 })()`
	ok, err := page.Eval(observe)
	check(err == nil && ok == true, "reader warmup failed")
	box := &view.Mailbox{Account: ac, Folder: "Archive"}
	for i := 0; i < 27; i++ {
		box.Items = append(box.Items, mc.Summary{UID: imap.UID(i + 100), Validity: 2, Parent: "performance", Subject: "Performance", Seen: true, From: "Test <user@example.org>"})
	}
	var timings [2][]time.Duration
	for i, r := range box.Items {
		m := &mc.Message{Summary: r, Body: "Synthetic test paragraph."}
		if i%2 == 1 {
			m.HTML = "<p>Synthetic test paragraph.</p>"
		}
		start := time.Now()
		host.Post(func() {
			state.Box.Set(box)
			state.Chosen.Set(box.Key(r))
			state.Message.Set(m)
		})
		select {
		case end := <-ready:
			if i > 0 {
				timings[i%2] = append(timings[i%2], end.Sub(start))
			}
		case <-time.After(3 * time.Second):
			check(false, "reader readiness timed out", i)
		}
		if i == 0 {
			ok, err = page.Eval(`(window.firstHeader=document.querySelector("article strong"),!!window.firstHeader)`)
			check(err == nil && ok == true, "missing initial header")
		}
	}
	ok, err = page.Eval(`(window.fixtureObserver.disconnect(),window.firstHeader===document.querySelector("article strong") && document.querySelectorAll("article").length===27)`)
	check(err == nil && ok == true, "unchanged message header was rebuilt")
	for i, kind := range []string{"plain", "html"} {
		samples := timings[i]
		slices.Sort(samples)
		fmt.Printf("reader %s n=%d median=%v p95=%v\n", kind, len(samples), samples[len(samples)/2], samples[(95*len(samples)+99)/100-1])
	}
}
