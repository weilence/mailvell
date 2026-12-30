package codec

import (
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mail"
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
	msg, err := DecodeMessage(mail.Summary{}, []byte(raw))
	if err != nil || !strings.Contains(msg.Body, "Plain version") || !strings.Contains(msg.HTML, "<b>Rich version</b>") || len(msg.InlineImages["logo"]) != 3 || len(msg.Attachments) != 0 {
		t.Fatalf("unexpected decoded MIME %v %+v", err, msg)
	}
	// Some clients mark referenced images as attachments. Keep the ID so
	// the reader can hide only images it managed to embed.
	attached, err := DecodeMessage(mail.Summary{}, []byte(strings.Replace(raw, "Disposition: inline", "Disposition: attachment; filename=logo.png", 1)))
	if err != nil || len(attached.Attachments) != 1 || attached.Attachments[0].ContentID != "logo" || len(attached.InlineImages["logo"]) != 3 {
		t.Fatal("lost attachment Content-ID", err)
	}
	plain, err := DecodeMessage(mail.Summary{}, []byte("Content-Type: text/plain\r\n\r\nJust plain"))
	if err != nil || plain.HTML != "" || plain.Body != "Just plain" {
		t.Fatalf("plain MIME %v %+v", err, plain)
	}
}

func TestDecodeMessageCharsets(t *testing.T) {
	for _, tc := range []struct{ label, raw, want string }{
		{"ascii", "Hello", "Hello"},
		{"GBK", "\xd6\xd0\xce\xc4", "中文"},
		{"gb2312", "\xd6\xd0\xce\xc4", "中文"},
		{"GB18030", "\x94\x39\xfc\x36", "😀"},
		{"Big5", "\xa4\xa4\xa4\xe5", "中文"},
		{"Shift_JIS", "\x93\xfa\x96\x7b", "日本"},
		{"ISO-8859-1", "caf\xe9", "café"},
		{"windows-1252", "\x80", "€"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			raw := "Content-Type: text/plain; charset=" + tc.label + "\r\n\r\n" + tc.raw
			msg, err := DecodeMessage(mail.Summary{}, []byte(raw))
			if err != nil || msg.Body != tc.want {
				t.Fatalf("got %q, %v, want %q", msg.Body, err, tc.want)
			}
		})
	}
}

func TestQuotedPrintablePlainText(t *testing.T) {
	raw := "Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"=3E=3E =E4=B8=AD=\r\n=E6=96=87=20\r\n> next=3Dline"
	msg, err := DecodeMessage(mail.Summary{}, []byte(raw))
	if err != nil || msg.Body != ">> 中文 \r\n> next=line" {
		t.Fatalf("decoded body %q, error %v", msg.Body, err)
	}
}

func TestDecodeMixedCharsetAlternatives(t *testing.T) {
	raw := strings.Join([]string{
		"Content-Type: multipart/alternative; boundary=m",
		"", "--m",
		"Content-Type: text/plain; charset=ASCII",
		"", "Hello", "--m",
		"Content-Type: text/html; charset=\"gbk\"",
		"Content-Transfer-Encoding: quoted-printable",
		"", "<p>=D6=D0=CE=C4</p>", "--m--", "",
	}, "\r\n")
	msg, err := DecodeMessage(mail.Summary{}, []byte(raw))
	if err != nil || msg.Body != "Hello" || msg.HTML != "<p>中文</p>" {
		t.Fatalf("plain %q, HTML %q, err %v", msg.Body, msg.HTML, err)
	}
}

func TestMessageAttachments(t *testing.T) {
	const inner = "From: a@example.org\r\nTo: b@example.org\r\nSubject: Test\r\nDate: Tue, 1 Jan 2019 12:00:00 +0000\r\nMessage-ID: <a@example.org>\r\n\r\nBody"
	for _, tc := range []struct {
		typ, disp, data, name string
		message               bool
	}{
		{"message/rfc822", "attachment", inner, "attachment.eml", true},
		{"message/global", "inline", inner, "attachment.eml", true},
		{"application/octet-stream", "attachment", inner, "attachment.eml", true},
		{"application/octet-stream", "attachment; filename=test.eml", inner, "test.eml", true},
		{"application/octet-stream", "attachment", "From: a@example.org\r\n\r\nBinary", "attachment.bin", false},
		{"text/plain", "attachment; filename=note.txt", inner, "note.txt", false},
	} {
		raw := "Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nOuter\r\n--b\r\nContent-Type: " + tc.typ + "\r\nContent-Disposition: " + tc.disp + "\r\n\r\n" + tc.data + "\r\n--b--\r\n"
		m, err := DecodeMessage(mail.Summary{}, []byte(raw))
		if err != nil || len(m.Attachments) != 1 || m.Body != "Outer" {
			t.Fatalf("%s: %v, %d attachments", tc.typ, err, len(m.Attachments))
		}
		a := m.Attachments[0]
		if a.Name != tc.name || a.IsMessage != tc.message || string(a.Data) != tc.data {
			t.Errorf("%s: %s, message=%v", tc.typ, a.Name, a.IsMessage)
		}
	}
}
