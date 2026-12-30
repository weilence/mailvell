package mailhtml

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestImageProtocol(t *testing.T) {
	png := testPNG(t)
	var requests atomic.Int32
	started, canceled := make(chan struct{}), make(chan struct{})
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/slow" {
			close(started)
			<-r.Context().Done()
			close(canceled)
			return
		}
		w.Write(png)
	})
	s := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	s.transport = tr
	defer s.Close()
	get := func(key string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "mailvell-resource://localhost/"+key, nil))
		return w
	}
	grant := s.Select(1, map[int]bool{9: true})[9]
	s.Replace(9, grant, map[string]string{"a": "http://images.example/a", "b": "http://images.example/slow"})
	for _, key := range []string{"missing", "a?url=forged", "%61"} {
		if get(key).Code != 404 {
			t.Fatal(key)
		}
	}
	done := make(chan *httptest.ResponseRecorder, 2)
	go func() { done <- get("a") }()
	go func() { done <- get("a") }()
	s.Show(2)
	select {
	case <-done:
		t.Fatal("loaded before display")
	case <-time.After(20 * time.Millisecond):
	}
	s.Show(1)
	for range 2 {
		w := <-done
		if !bytes.Equal(w.Body.Bytes(), png) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("wrong protocol response")
		}
	}
	if requests.Load() != 1 {
		t.Fatal("duplicate requests")
	}
	go func() { done <- get("b") }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("did not start")
	}
	s.Select(1, nil)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("revocation did not cancel request")
	}
	if (<-done).Body.Len() == len(png) || get("a").Code != 404 {
		t.Fatal("revoked image returned")
	}
	renewed := s.Select(1, map[int]bool{9: true})[9]
	if renewed == grant {
		t.Fatal("reused revoked grant")
	}
	s.Replace(9, grant, map[string]string{"old": "http://images.example/old"})
	if get("old").Code != 404 {
		t.Fatal("stale render installed resources")
	}
	s.Replace(9, renewed, map[string]string{"c": "http://images.example/c"})
	s.Select(3, nil)
	if get("c").Code != 404 {
		t.Fatal("stale image after switch")
	}
}

func TestImageRegistration(t *testing.T) {
	raw := `<style>p{background:url('https://cdn.example/a')}</style><picture><source srcset="https://cdn.example/a 1x, https://cdn.example/b 2x"><img src="https://cdn.example/a"></picture><table background="https://cdn.example/a"></table>`
	doc, err := Render(raw, nil, true, false)
	if err != nil || len(doc.Resources) != 2 || strings.Contains(doc.HTML, "cdn.example") || strings.Contains(doc.HTML, "img-src data: http:") {
		t.Fatal(doc.HTML, err)
	}
	for id, u := range doc.Resources {
		if strings.HasSuffix(u, "/a") && strings.Count(doc.HTML, ImageOrigin()+"/"+id) != 4 {
			t.Fatal("not shared across resource types")
		}
	}
	next, _ := Render(raw, nil, true, false)
	for id := range next.Resources {
		if _, ok := doc.Resources[id]; ok {
			t.Fatal("resource id reused")
		}
	}
}
