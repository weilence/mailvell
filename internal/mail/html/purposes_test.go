package mailhtml

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestPurposeRules(t *testing.T) {
	rules := loadPurposes(os.DirFS("../../../resources"))
	const sender = "notifications@github.com"
	const target = "https://github.com/notifications/beacon/sample.gif?notification_id=private"
	original := bundledPurposes
	bundledPurposes = func() []purposeRule { return rules }
	t.Cleanup(func() { bundledPurposes = original })
	session := NewImages(new(mygo.Page), mc.ImageProxySettings{})
	defer session.Close()
	session.transport = fixtureTransport(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	grant := session.Select(1, map[int]ImageAccess{1: {Mode: mc.ImageSmart, Sender: sender}})[1]
	session.Replace(1, grant, map[string]ImageResource{"pixel": {URL: target, HiddenPixel: true}})
	session.Show(1)
	w := httptest.NewRecorder()
	session.ServeHTTP(w, httptest.NewRequest("GET", "mailvell-resource://localhost/pixel", nil))
	updates := session.TrackerUpdates()
	if w.Code != 404 || len(updates) != 1 || len(updates[0].Blocked) != 1 {
		t.Fatal("purpose must not allow the image")
	}
	hit := updates[0].Blocked[0]
	info := matchPurpose(rules, sender, target)
	if !hit.HasHelp || hit.Purpose != info.Description || hit.Sender != sender || hit.Documentation != info.Documentation {
		t.Fatal("missing purpose")
	}

	if !strings.Contains(info.Description, "已读") || !strings.HasPrefix(info.Documentation, "https://docs.github.com/") {
		t.Fatal(info)
	}
	for _, raw := range []string{"https://github.com/other", "https://github.com/notifications/beacon-copy/x", "https://sub.github.com/notifications/beacon/x", "http://github.com/notifications/beacon/x", "https://github.com:8443/notifications/beacon/x"} {
		if matchPurpose(rules, sender, raw).Description != "" {
			t.Fatal(raw)
		}
	}
	if matchPurpose(rules, "other@example.org", target).Description != "" {
		t.Fatal("wrong sender")
	}
	data, err := json.Marshal(updates)
	if err != nil || strings.Contains(string(data), "https:") || strings.Contains(string(data), "private") {
		t.Fatal("link passed to page")
	}

	const fixture = `{"version":1,"revision":1,"rules":[{"sender":"test@example.org","host":"example.org","pathPrefix":"/open/","description":"example","documentation":"https://docs.example.org/help"}]}`
	load := func(raw string) []purposeRule {
		return loadPurposes(fstest.MapFS{"tracking/purposes.json": {Data: []byte(raw)}})
	}
	if matchPurpose(load(fixture), "test@example.org", "https://example.org/open/x").Description != "example" {
		t.Fatal("custom rule ignored")
	}
	for _, bad := range []string{fixture + "{}", strings.Replace(fixture, "https:", "http:", 1), strings.Replace(fixture, "docs.example.org", "docs.example.org.invalid", 1), strings.Replace(fixture, "1", "2", 1), strings.Replace(fixture, "{", `{"allow":true,`, 1)} {
		if len(load(bad)) != 0 {
			t.Fatal("invalid rule accepted")
		}
	}
}
