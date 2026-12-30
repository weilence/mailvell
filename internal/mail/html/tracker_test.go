package mailhtml

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestTrackerEndpoints(t *testing.T) {
	for _, test := range []struct{ raw, provider string }{
		{"https://news.us1.list-manage.com/track/open.php?u=sample", "Mailchimp"},
		{"https://LIST-MANAGE.com./track/open.php", "Mailchimp"},
		{"https://u.sendgrid.net/wf/open?data=sample", "SendGrid"},
		{"https://mail.example/wf/open?upn=sample", "SendGrid"},
		{"https://ea.pstmrk.it/open?m=sample", "Postmark"},
		{"https://news.list-manage.com/product.png?utm_content=sample", ""},
		{"https://notlist-manage.com/track/open.php", ""},
		{"https://list-manage.com.example/track/open.php", ""},
		{"https://sendgrid.net.example/wf/open", ""},
		{"https://images.example/wf/open?file=ordinary", ""},
		{"https://images.example/open?m=sample", ""},
		{"https://images.example/avatar.png?id=" + strings.Repeat("x", 400), ""},
	} {
		u, err := url.Parse(test.raw)
		if err != nil {
			t.Fatal(err)
		}
		got := trackerReason(u, false)
		if got != "" && test.provider == "" || !strings.HasPrefix(got, test.provider) {
			t.Errorf("%s: got %q", u.Host, got)
		}
	}
}

func TestHiddenPixelEvidence(t *testing.T) {
	for _, test := range []struct {
		attrs   string
		blocked bool
	}{
		{`width=1 height=1 style="display:none"`, true},
		{`hidden width=0 height=0`, true},
		{`style="width: 1px; Height: 0px; visibility: hidden !important"`, true},
		{`width=1 height=1 style="opacity:0.0"`, true},
		{`width=1 height=1`, false},
		{`style="display:none" width=600 height=100`, false},
		{`width=1 height=1 style="display:none;display:block"`, false},
		{`style="width:1%;height:1px;opacity:0"`, false},
		{`style="display:none"`, false},
		{`width=1 height=1 style="width:100%;display:none"`, false},
	} {
		raw := `<div style="background:url(https://images.example/p)"></div><img srcset="https://images.example/p 1x" ` + test.attrs + `>`
		for _, allow := range []bool{true, false} {
			doc, err := Render(raw, nil, allow, false)
			if err != nil || !doc.Remote || allow && len(doc.Resources) != 1 || !allow && len(doc.Resources) != 0 {
				t.Fatal(test, err)
			}
			for _, r := range doc.Resources {
				if r.HiddenPixel != test.blocked {
					t.Errorf("%s got hidden=%v", test.attrs, r.HiddenPixel)
				}
			}
		}
	}
	// Never combine the size of a layout spacer with a different hidden element.
	doc, err := Render(`<img width=1 height=1 src="https://images.example/p"><img hidden src="https://images.example/p">`, nil, true, false)
	if err != nil || len(doc.Resources) != 1 {
		t.Fatal(err)
	}
	for _, r := range doc.Resources {
		if r.HiddenPixel {
			t.Fatal("combined unrelated evidence")
		}
	}
}

func TestTrackerRedirectAndException(t *testing.T) {
	var start, pixel, next atomic.Int32
	png := testPNG(t)
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			start.Add(1)
			http.Redirect(w, r, "/wf/open?upn=secret", 302)
		case "/wf/open":
			pixel.Add(1)
			http.Redirect(w, r, "/other", 302)
		case "/other":
			next.Add(1)
			w.Write(png)
		case "/failed":
			w.WriteHeader(500)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	s.transport = tr
	defer s.Close()
	get := func(key string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "mailvell-resource://localhost/"+key, nil)
		s.ServeHTTP(w, req)
		return w.Code
	}
	open := func(id int) {
		grant := s.Select(id, map[int]ImageAccess{id: {Mode: mc.ImageStrict}})[id]
		s.Replace(id, grant, map[string]ImageResource{
			"start":  {URL: "http://images.example/start"},
			"pixel":  {URL: "http://images.example/wf/open?upn=secret"},
			"other":  {URL: "http://images.example/other", HiddenPixel: true},
			"failed": {URL: "http://images.example/failed"},
		})
		s.Show(id)
	}
	open(1)
	if get("failed") != 404 {
		t.Fatal("unexpected success")
	}
	if updates := s.TrackerUpdates(); len(updates) != 1 || updates[0].Failed != 1 || len(updates[0].Blocked) != 0 {
		t.Fatal("failure treated as tracker")
	}
	if get("start") != 404 || get("pixel") != 404 || pixel.Load() != 0 || start.Load() != 1 {
		t.Fatal("tracker reached network")
	}
	changes := s.TrackerUpdates()
	if len(changes) != 1 || len(changes[0].Blocked) != 1 || changes[0].Blocked[0].Domain != "images.example" {
		t.Fatal(changes)
	}
	data, _ := json.Marshal(changes)
	if changes[0].Blocked[0].Purpose != "这些图片通常用于统计邮件打开情况。" || strings.Contains(string(data), "Reason") || strings.Contains(string(data), "secret") {
		t.Fatal("expected a plain-language explanation without technical details")
	}
	id := changes[0].Blocked[0].ID
	s.AllowTracker(2, id)
	s.AllowTracker(1, id+1)
	if len(s.TrackerUpdates()) != 0 {
		t.Fatal("wrong card or tracker accepted")
	}
	s.AllowTracker(1, id)
	updates := s.TrackerUpdates()
	if len(updates) != 1 || len(updates[0].Retry) != 2 {
		t.Fatal(updates)
	}
	retry := func(key string) string {
		return strings.TrimPrefix(updates[0].Retry[ImageOrigin()+"/"+key], ImageOrigin()+"/")
	}
	if len(s.cards[1].keys) != 3 || len(s.resources) != 3 {
		t.Fatal("merged tracker retained stale keys")
	}
	firstRetry := retry("start")
	if firstRetry != retry("pixel") || get(firstRetry) != 404 || pixel.Load() != 1 || start.Load() != 1 || next.Load() != 0 {
		t.Fatal("exception bypassed subsequent checks or fetched first hop twice")
	}
	changes = s.TrackerUpdates()
	if len(changes) != 1 || len(changes[0].Blocked) != 1 {
		t.Fatal(changes)
	}
	s.AllowTracker(1, changes[0].Blocked[0].ID)
	updates = s.TrackerUpdates()
	if len(updates) != 1 || get(retry(firstRetry)) != 200 || next.Load() != 1 {
		t.Fatal("allowed target did not load")
	}
	open(2)
	s.AllowTracker(2, id)
	if get("pixel") != 404 || pixel.Load() != 1 {
		t.Fatal("exception survived reopen")
	}
}

func TestPersistentTrackerAccess(t *testing.T) {
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	defer s.Close()
	var count atomic.Int32
	s.transport = fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		http.Redirect(w, r, "https://sub.images.example/wf/open?upn=test", 302)
	})
	access := func(hosts ...string) uint64 {
		return s.Select(1, map[int]ImageAccess{1: {Sender: "sender@example.org", Mode: mc.ImageSmart, Hosts: hosts}})[1]
	}
	grant := access()
	s.Replace(1, grant, map[string]ImageResource{"pixel": {URL: "http://images.example/wf/open?upn=test"}, "logo": {URL: "http://images.example/logo"}})
	s.Show(1)
	get := func(key string) {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "mailvell-resource://localhost/"+key, nil))
		if w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
	get("pixel")
	updates := s.TrackerUpdates()
	if len(updates) != 1 || len(updates[0].Blocked) != 1 || count.Load() != 0 {
		t.Fatal(updates)
	}
	id := updates[0].Blocked[0].ID
	if hit, ok := s.TrackerFor(1, id); !ok || hit.Sender != "sender@example.org" {
		t.Fatal(hit)
	}
	if _, ok := s.TrackerFor(2, id); ok {
		t.Fatal("wrong card")
	}
	if access("images.example") != grant {
		t.Fatal("rebuilt on add")
	}
	if _, ok := s.TrackerFor(1, id); ok {
		t.Fatal("stale ID")
	}
	updates = s.TrackerUpdates()
	if len(updates) != 1 || len(updates[0].Retry) != 1 {
		t.Fatal(updates)
	}
	key := strings.TrimPrefix(updates[0].Retry[ImageOrigin()+"/pixel"], ImageOrigin()+"/")
	get(key)
	updates = s.TrackerUpdates()
	if len(updates) != 1 || len(updates[0].Blocked) != 1 || updates[0].Blocked[0].Domain != "sub.images.example" || count.Load() != 1 {
		t.Fatal(updates)
	}
	if access() == grant {
		t.Fatal("old grant survived removal")
	}
	get(key)
	if count.Load() != 1 {
		t.Fatal("revoked request escaped")
	}
}
