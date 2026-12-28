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

func TestDecodeHTMLAlternativesAndInlinePictures(t *testing.T) {
	raw := strings.Join([]string{
		"MIME-Version: 1.0",
		"Content-Type: multipart/related; boundary=related",
		"",
		"--related",
		"Content-Type: multipart/alternative; boundary=alternative",
		"",
		"--alternative",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Plain version",
		"--alternative",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p><b>Rich version</b><img src=\"cid:logo\"></p>",
		"--alternative--",
		"--related",
		"Content-Type: image/png",
		"Content-ID: <logo>",
		"Content-Disposition: inline",
		"Content-Transfer-Encoding: base64",
		"",
		"AQID",
		"--related--",
		"",
	}, "\r\n")
	msg, err := DecodeMessage(Summary{}, []byte(raw))
	if err != nil || !strings.Contains(msg.Body, "Plain version") || !strings.Contains(msg.HTML, "<b>Rich version</b>") || len(msg.InlineImages["logo"]) != 3 || len(msg.Attachments) != 0 {
		t.Fatalf("unexpected decoded MIME %v %+v", err, msg)
	}
	plain, err := DecodeMessage(Summary{}, []byte("Content-Type: text/plain\r\n\r\nJust plain"))
	if err != nil || plain.HTML != "" || plain.Body != "Just plain" {
		t.Fatalf("plain MIME %v %+v", err, plain)
	}
}
