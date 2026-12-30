package mailhtml

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPackagedTrackingRules(t *testing.T) {
	index := loadRulePacks(os.DirFS("../../../resources"))
	old := bundledRules
	bundledRules = func() ruleIndex { return index }
	t.Cleanup(func() { bundledRules = old })
	for _, tc := range []struct{ target, source string }{
		{"e.customeriomail.com/e/o/abc", "EasyPrivacy"},
		{"other.e.customeriomail.com/e/o/abc", ""},
		{"mail.sendcloud.net/track/abc", "EasyPrivacy"},
		{"sendcloud.net/track/abc", ""},
		{"mail.sendcloud.net/trackers/abc", ""},
		{"news.substackcdn.com/open", ""},
		{"news.substackcdn.com/open?id=1", "EasyPrivacy"},
		{"BEEHIIV.COM./ss/o/id", "Trocker"},
		{"a.b.beehiiv.com/ss/o/id", "Trocker"},
		{"beehiiv.com.example/ss/o/id", ""},
		{"notbeehiiv.com/ss/o/id", ""},
		{"news.constantcontact.com/images/p1x1.gif?x=1", "Trocker"},
		{"news.constantcontact.com/images/p1x1.gif.png", ""},
		{"images.example/logo?next=beehiiv.com/ss/o/id", ""},
	} {
		u, err := url.Parse("https://" + tc.target)
		if err != nil {
			t.Fatal(err)
		}
		got := trackerReason(u, false)
		if (got != "") != (tc.source != "") || !strings.HasPrefix(got, tc.source) {
			t.Errorf("%s: %q", tc.target, got)
		}
	}
	tr := fixtureTransport(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://beehiiv.com/ss/o/id", http.StatusFound)
	})
	for _, raw := range []string{"http://images.example/redirect", "https://beehiiv.com/ss/o/id"} {
		_, err := download(t.Context(), tr, raw, maxImage, trackerPolicy{})
		var hit *trackerHit
		if !errors.As(err, &hit) || hit.domain != "beehiiv.com" || !strings.HasPrefix(hit.reason, "Trocker") {
			t.Fatal(raw, err)
		}
	}
}

func TestBrokenPackIsIsolated(t *testing.T) {
	files := fstest.MapFS{"tracking/trocker/rules.txt": {Data: []byte("# data\r\nexample.org /open\r\n")}}
	for _, invalid := range []string{"", "bad.example /ok/\nmalformed", "bad.example /", "bad.example /ok/\n#" + strings.Repeat("x", 256<<10)} {
		if invalid != "" {
			files["tracking/easyprivacy/rules.txt"] = &fstest.MapFile{Data: []byte(invalid)}
		}
		index := loadRulePacks(files)
		if len(index) != 1 || len(index["example.org"]) != 1 {
			t.Fatal(index)
		}
	}
}
