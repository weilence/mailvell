package mailhtml

import (
	"bytes"
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestImageStoreRestartAndClear(t *testing.T) {
	for _, keys := range []*vault.Keys{vault.Plain(), testutil.Keys} {
		dir := t.TempDir()
		ac := account.Account{ID: "one"}
		ctx := t.Context()
		png := testPNG(t)
		var hits atomic.Int32
		tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Cache-Control", "max-age=120")
			w.Write(png)
		})
		for pass := 0; pass < 2; pass++ {
			db, err := storage.Open(dir, keys)
			if err != nil {
				t.Fatal(err)
			}
			s := &Images{transport: tr, slots: make(chan struct{}, 6)}
			s.SetImageStore(db)
			load := func(want int32) {
				t.Helper()
				data, err := s.download(&resource{url: "http://images.example/a", card: &imageCard{ctx: ctx, access: ImageAccess{Scope: storage.Scope(ac)}}})
				if err != nil || !bytes.Equal(data.data, png) || hits.Load() != want {
					t.Fatal(pass, hits.Load(), err)
				}
			}
			load(1)
			if n, err := db.RemoteImageUsage(ctx, ac); err != nil || n == 0 {
				t.Fatal(n, err)
			}
			if pass > 0 {
				epoch := db.ImageEpoch()
				if err := db.ClearRemoteImages(ctx, ac); err != nil {
					t.Fatal(err)
				}
				if err := db.WriteRemoteImage(ctx, storage.Scope(ac), "old", []byte("{}"), png, epoch); err == nil {
					t.Fatal("late write after clear")
				}
				load(2)
				if err := db.DeleteAccountCache(ctx, ac); err != nil {
					t.Fatal(err)
				}
				if n, err := db.RemoteImageUsage(ctx, ac); err != nil || n != 0 {
					t.Fatal(n, err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestConditionalImageRedirect(t *testing.T) {
	png := testPNG(t)
	var hits atomic.Int32
	const modified = "Sun, 06 Nov 1994 08:49:37 GMT"
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		etag, date := r.Header.Get("If-None-Match"), r.Header.Get("If-Modified-Since")
		if n == 4 {
			if etag != `"v1"` || date != modified || r.URL.Path != "/asset" {
				t.Error(n, etag, date)
			}
			w.Header().Set("Cache-Control", "max-age=60")
			w.WriteHeader(304)
			return
		}
		if etag != "" || date != "" {
			t.Error("validator leaked", n)
		}
		if r.URL.Path == "/start" {
			w.Header().Set("Cache-Control", "max-age=120")
			http.Redirect(w, r, "/asset", 302)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", modified)
		w.Write(png)
	})
	s := &Images{transport: tr, slots: make(chan struct{}, 6)}
	for _, want := range []int32{2, 4, 4} {
		data, err := s.download(&resource{card: &imageCard{ctx: t.Context(), access: ImageAccess{Scope: "one"}}, url: "http://images.example/start"})
		if err != nil || !bytes.Equal(data.data, png) || hits.Load() != want {
			t.Fatal(hits.Load(), err)
		}
	}
}

func TestStaticImageLifetime(t *testing.T) {
	png := testPNG(t)
	for _, tc := range []struct {
		path, control string
		want          int32
	}{
		{"/A.PNG", "", 1}, {"/logo.svg?recipient=1", "", 2}, {"/dynamic", "", 2}, {"/a.png", "no-store", 2}, {"/a.png", "no-cache", 2}, {"/a.png", "max-age=0", 2},
	} {
		var hits atomic.Int32
		tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if tc.control != "" {
				w.Header().Set("Cache-Control", tc.control)
			}
			w.Write(png)
		})
		s := &Images{transport: tr, slots: make(chan struct{}, 6)}
		for range 2 {
			_, err := s.download(&resource{card: &imageCard{ctx: t.Context(), access: ImageAccess{Scope: "a"}}, url: "http://images.example" + tc.path})
			if err != nil {
				t.Fatal(err)
			}
		}
		if hits.Load() != tc.want {
			t.Error(tc, hits.Load())
		}
	}
}

func TestSharedDownloadSurvivesOneCardClosing(t *testing.T) {
	png := testPNG(t)
	release := make(chan struct{})
	var hits atomic.Int32
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
			w.Write(png)
		case <-r.Context().Done():
		}
	})
	s := &Images{transport: tr, slots: make(chan struct{}, 6)}
	run := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := s.download(&resource{card: &imageCard{ctx: ctx, access: ImageAccess{Scope: "a"}}, url: "http://images.example/shared"})
			done <- err
		}()
		return done
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, b := run(ctx), run(t.Context())
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		ready := false
		for _, f := range s.flights {
			ready = f.waiters == 2
		}
		s.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("downloads were not shared")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	err := <-a
	close(release)
	if err == nil || <-b != nil || hits.Load() != 1 {
		t.Fatal(err, hits.Load())
	}
}
