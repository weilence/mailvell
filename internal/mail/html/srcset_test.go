package mailhtml

import (
	"strings"
	"testing"
)

func TestSrcsetCandidates(t *testing.T) {
	raw := `data:image/png;base64,AAAA 1x, https://x.test/a,b 2x, https://x.test/bad 1x 2x, https://x.test/large 640w 480h, https://x.test/bad 0w, cid:icon .5x, https://x.test/z, https://x.test/end 2e0x`
	var l resourceList
	out, remote := l.candidates(raw, false, true, func(s string) string { return "embedded-" + s })
	if !remote || len(l.byID) != 4 || l.byURL["https://x.test/a,b"] == "" || l.byURL["https://x.test/bad"] != "" || strings.Contains(out, "x.test") || !strings.Contains(out, "embedded-icon .5x") || !strings.Contains(out, "data:image/png;base64,AAAA 1x") {
		t.Fatal(out, l.byURL)
	}
	for _, bad := range []string{"1h", "1w 1x", "-1x", "1x 2x", "0w", "1.0w", "2.x", "(x,y)"} {
		if _, remote := l.candidates("https://x.test/a "+bad, false, false, nil); remote {
			t.Error(bad)
		}
	}
}
