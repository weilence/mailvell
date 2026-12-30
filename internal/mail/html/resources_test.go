package mailhtml

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkRenderRemoteImages(b *testing.B) {
	var html strings.Builder
	for n := range 20 {
		fmt.Fprintf(&html, `<table><tr><td style="background:url(https://images.example/%d)"><img src="https://images.example/%d" srcset="https://images.example/%d 1x, https://images.example/%d-large 2x"></td></tr></table>`, n, n, n, n)
	}
	raw := html.String()
	for _, allow := range []bool{false, true} {
		b.Run(fmt.Sprintf("allow=%v", allow), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Render(raw, nil, allow, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
