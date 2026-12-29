//go:build reader_smoke && (windows || darwin)

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/html"
	view "github.com/weilence/mailvell/internal/ui"
)

// Exercise the real bridge, DOM and frame layout without network or disk.
// Measure readiness rather than paint: hidden windows can suspend rAF.
func measureReader(host *ui.Context, web *mygo.WebView, state *view.State, ac account.Account, waitFor func(string)) {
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
		box.Items = append(box.Items, mail.Summary{UID: mail.LocalID(i + 100), Validity: 2, Parent: "performance", Subject: "Performance", Seen: true, From: "Test <user@example.org>"})
	}
	var timings [2][]time.Duration
	for i, r := range box.Items {
		m := &mail.Message{Summary: r, Body: "Synthetic test paragraph."}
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
	ok, err = page.Eval(`window.firstHeader===document.querySelector("article strong") && document.querySelectorAll("article").length===27`)
	check(err == nil && ok == true, "unchanged message header was rebuilt")
	for _, rows := range []int{500, 2200} {
		raw := "<table bgcolor=#fff>" + strings.Repeat("<tr><td style='color:#333'>Example</td></tr>", rows) + "</table>"
		doc, err := mailhtml.Render(raw, nil, false, true)
		check(err == nil, err)
		start := time.Now()
		ok, err := page.Eval(fmt.Sprintf(`window.renderConversation({Reset:true,Dark:true,Scale:1,Order:[%d],Selected:%d,
			Cards:[{ID:%d,Open:true,Body:{HTML:%q}}]})`, rows, rows, rows, doc.HTML))
		check(err == nil && ok == true, "long table", err)
		select {
		case end := <-ready:
			fmt.Println("table rows", rows, "ready", end.Sub(start))
		case <-time.After(3 * time.Second):
			check(false, "long table timed out")
		}
		colors, err := page.Eval(`(() => {
			const d=document.querySelector('article.selected iframe').contentDocument;
			return getComputedStyle(d.querySelector('table')).backgroundColor+'/'+getComputedStyle(d.querySelector('td')).color;
		})()`)
		want := "rgb(24, 24, 27)/rgb(244, 244, 245)"
		if rows == 2200 {
			want = "rgb(255, 255, 255)/rgb(51, 51, 51)"
		}
		check(err == nil && colors == want, "long table contrast", colors, err)
	}
	waitFor("window.fixtureObserver.disconnect(),true")
	// Exercise the same focus change as the native collapse-all command.
	// Scroll away from the selection first so restoring the previous anchor
	// would leave its header outside the viewport.
	ok, err = page.Eval(`(() => {
 const order=Array.from({length:27},(_,i)=>10000+i);
 const cards=order.map(ID=>({ID, Name:"Sample", Open:true, Body:{HTML:"<p style='height:600px'>Sample</p>"}}));
 const state={Order:order, Cards:cards, Selected:order[0], Focus:10000, Scale:1};
 window.renderConversation(state);
 window.collapseFixture=()=>window.renderConversation({...state,Order:null,Focus:10001,
   Cards:cards.map(({ID,Name})=>({ID,Name,Open:false}))});
 return true;
 })()`)
	check(err == nil && ok == true, "setup long thread", err)
	waitFor(`!document.querySelector(".staging") && document.querySelectorAll("iframe").length===27 && [...document.querySelectorAll("iframe")].every(f=>f.clientHeight>=600)`)
	ok, err = page.Eval(`(() => {
 window.dispatchEvent(new Event("wheel"));
 window.scrollTo(0,document.documentElement.scrollHeight);
 return scrollY>innerHeight && document.querySelector(".selected header").getBoundingClientRect().bottom<0;
 })()`)
	check(err == nil && ok == true, "could not scroll away from selected header", err)
	ok, err = page.Eval("window.collapseFixture()")
	check(err == nil && ok == true, "collapse long thread", err)
	ok, err = page.Eval(`(() => {
 const header=document.querySelector(".selected header");
 const r=header.getBoundingClientRect();
 return !document.querySelector("iframe") && r.top>=0 && r.bottom<=innerHeight &&
   header.contains(document.elementFromPoint(r.left+r.width/2,r.top+r.height/2));
 })()`)
	check(err == nil && ok == true, "selected header missing after collapse", err)
	fmt.Println("collapsed long thread from bottom to selected header")
	for i, kind := range []string{"plain", "html"} {
		samples := timings[i]
		slices.Sort(samples)
		fmt.Printf("reader %s n=%d median=%v p95=%v\n", kind, len(samples), samples[len(samples)/2], samples[(95*len(samples)+99)/100-1])
	}
}

// Compare the painted divider's viewport coordinate through a short mail,
// the next header-only update and a delayed, scrollable iframe.
func checkSingleDivider(page *mygo.Page) {
	before, err := page.Eval(`(() => {
 const show=(id,body)=>window.renderConversation({Order:[id],Selected:id,Focus:id,Scale:1,
 Cards:[{ID:id,Open:true,Name:id===30000?"Alice":"测试用户",To:"Recipient",Date:"2026-01-01",Body:body}]});
 window.dividerTop=()=>document.querySelector(".body").getBoundingClientRect().top;
 show(30000,{Plain:[{Runs:[{Text:"Short"}]}]});
 const top=window.dividerTop();
 show(30001,null);
 return [top,window.dividerTop()];
 })()`)
	check(err == nil, "divider setup", err)
	_, err = page.Eval(`window.renderConversation({Selected:30001, Focus:30001, Scale:1,
 Cards:[{ID:30001,Open:true,Name:"测试用户",To:"Recipient",Date:"2026-01-01",Body:{HTML:"<p style='height:2400px'>Tall</p>"}}]})`)
	check(err == nil, "load long body", err)
	var after any
	for i := 0; i < 60; i++ {
		after, err = page.Eval(`document.querySelector("iframe")?.clientHeight>=2400 && window.dividerTop()`)
		if _, ok := after.(float64); ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	coords, ok := before.([]any)
	check(err == nil && ok && len(coords) == 2 && coords[0] == after && coords[1] == after, "single divider moved", before, after, err)
	fmt.Println("stable single message divider", before, after)
}

// Drive header and body updates separately so the intermediate state is
// deterministic even when the local cache completes within one frame.
func checkPageSwap(page *mygo.Page, waitFor func(string)) {
	ok, err := page.Eval(`(() => {
 const send=(id,Body,Reset=false)=>window.renderConversation({Order:[id],Selected:id,Focus:id,Scale:1,Reset,
 Cards:[{ID:id,Open:true,Name:"Message "+id,To:"Recipient",Date:"Today",Body}]});
 window.fixtureShow=send;
 send(40000,{Plain:[{Runs:[{Text:"Previous mail"}]}]});
 const previous=document.querySelector(".page");
 send(40001,null);
 const retained=()=>previous.isConnected && previous.inert && previous.querySelector(".plain").textContent==="Previous mail" &&
   getComputedStyle(previous).opacity==="1" && document.querySelectorAll(".page").length===2 &&
   getComputedStyle(document.querySelector(".staging")).opacity==="0";
 if(!retained()) return false;
 send(40001,{HTML:"<p>Superseded</p>"});
 const discarded=document.querySelector(".staging iframe");
 send(40002,null);
 if(!retained() || discarded.isConnected) return false;
 send(40002,{HTML:"<p>Selected mail</p>"});
 return retained();
 })()`)
	check(err == nil && ok == true, "previous page disappeared before body layout", err)
	waitFor(`document.querySelectorAll(".page").length===1 && !document.querySelector(".page").inert &&
 document.querySelector("iframe")?.style.visibility==="visible" &&
 document.querySelector("iframe").contentDocument.body.textContent==="Selected mail"`)
	ok, err = page.Eval(`(window.fixtureShow(40003,null),!!document.querySelector(".staging .loading"))`)
	check(err == nil && ok == true, "slow read was not staged", err)
	waitFor(`document.querySelectorAll(".page").length===1 && !!document.querySelector(".page:not([inert]) .loading")`)
	ok, err = page.Eval(`(() => {
 window.fixtureShow(40004,{Plain:[{Runs:[{Text:"Ready"}]}]});
 if(document.querySelector(".plain")?.textContent!=="Ready" || document.querySelector(".staging")) return false;
 window.fixtureShow(40005,null,true);
 if(document.querySelector(".plain") || !document.querySelector(".staging .loading")) return false;
 window.fixtureShow(40006,null);
 window.renderConversation({Order:[],Cards:[],Selected:0,Focus:40007,Scale:1});
 return !document.querySelector("article,.staging");
 })()`)
	check(err == nil && ok == true, "clear or mailbox change retained old page", err)
	fmt.Println("atomic page swap, superseded selections and slow reads")
}

// Separate the selection and body deliveries to expose a header-only first
// frame after clearing the previous folder, even on a fast cache hit.
func checkFolderOpen(host *ui.Context, page *mygo.Page, state *view.State, ac account.Account, layout func(), waitFor func(string)) {
	row := mail.Summary{UID: 20, Validity: 7, Subject: "First in folder"}
	box := &view.Mailbox{Account: ac, Folder: "Apache", Items: []mail.Summary{row}}
	host.Post(func() { state.Box.Set(box) })
	layout()
	height, err := page.Eval("innerHeight")
	check(err == nil, "empty viewport", err)
	host.Post(func() {
		state.StatusKind.Set(view.StatusReading)
		state.Chosen.Set(box.Key(row))
	})
	waitFor(`!!document.querySelector(".loading")`)
	staged, err := page.Eval(`!!document.querySelector(".staging .loading")`)
	check(err == nil, "inspect staged page", err)
	host.Post(func() {
		state.Message.Set(&mail.Message{Summary: row, HTML: "<p>Folder body</p>"})
		state.StatusKind.Set(view.StatusPlain)
	})
	layout()
	waitFor(`!document.querySelector(".staging") && document.querySelector("iframe")?.style.visibility==="visible"`)
	final, err := page.Eval("innerHeight")
	fmt.Println("first selection after folder change: viewport", height, final, "staged", staged)
	check(err == nil && height == final && staged == true, "first selection changed viewport or exposed header early", err)
}
