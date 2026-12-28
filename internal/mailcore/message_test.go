package mailcore

import (
	"strings"
	"testing"
)

func TestHTMLText(t *testing.T) {
	got := HTMLText("<html><head><title>Invisible</title></head><body><p>Hello</p><script>danger</script><img src='https://example.net/pixel'><p>World</p></body></html>")
	if strings.Contains(got, "danger") || strings.Contains(got, "Invisible") || !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
		t.Fatalf("unexpected preview %q", got)
	}
}
