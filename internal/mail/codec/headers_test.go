package codec

import (
	"testing"

	"github.com/weilence/mailvell/internal/mail"
)

func TestParseThreadHeaders(t *testing.T) {
	raw := []byte("Message-ID: <child@example.org>\r\n" +
		"In-Reply-To: <invalid> <parent@example.org> <other@example.org>\r\n" +
		"References: <root@example.org>\r\n <parent@example.org>\r\n\r\n")
	got := ParseHeaders(raw)
	if !got.Headers.Complete || got.MessageID != "child@example.org" || got.Parent != "parent@example.org" || got.Thread.References != "root@example.org parent@example.org" {
		t.Fatal(got)
	}
	summary := mail.Summary{MessageID: "envelope@example.org", Parent: "wrong@example.org"}
	summary.ApplyHeaders(got)
	if summary.MessageID != got.MessageID || summary.Parent != got.Parent || summary.Thread != got.Thread {
		t.Fatal(summary)
	}
}

func TestThreadHeadersAbsentAndFailed(t *testing.T) {
	empty := ParseHeaders([]byte("\r\n"))
	if !empty.Headers.Complete || empty.MessageID != "" || empty.Parent != "" || empty.Thread.References != "" {
		t.Fatal(empty)
	}
	summary := mail.Summary{MessageID: "fallback@example.org", Parent: "parent@example.org"}
	summary.ApplyHeaders(empty)
	if summary.MessageID != "fallback@example.org" || summary.Parent != "parent@example.org" {
		t.Fatal(summary)
	}
	for _, bad := range [][]byte{nil, []byte("not a header\r\n\r\n")} {
		if got := ParseHeaders(bad); got.Headers.Complete {
			t.Fatal("invalid fetch must remain incomplete", got)
		}
	}
}

func TestStandardAddressAndListHeaders(t *testing.T) {
	raw := []byte("From: \"Example via list\" <list@example.org>\r\n" +
		"Sender: list-owner@example.org\r\nReply-To: \"Actual Author\" <author@example.org>, second@example.org\r\n" +
		"To: dev@example.org\r\nCc: \"Doe, Jane\" <jane@example.org>\r\n" +
		"Subject: =?UTF-8?Q?=E6=B5=8B=E8=AF=95?=\r\nDate: Mon, 28 Dec 2026 10:00:00 +0000\r\n" +
		"List-Id: Example <dev.example.org>\r\nList-Post: <https://example.org/list>, <mailto:dev@example.org?bcc=hidden@example.org>\r\n" +
		"List-Unsubscribe: <mailto:dev-unsubscribe@example.org>\r\nResent-From: relay@example.org\r\n\r\n")
	got := ParseHeaders(raw)
	var s mail.Summary
	s.ApplyHeaders(got)
	if !s.Headers.Complete || AddressDisplay(s.From, true) != "Example via list <list@example.org>" ||
		AddressDisplay(s.ReplyTo, false) != "Actual Author, second@example.org" ||
		AddressDisplay(s.Cc, true) != "Doe, Jane <jane@example.org>" ||
		s.Headers.Sender != "<list-owner@example.org>" || s.Subject != "测试" || s.Date.Year() != 2026 ||
		s.Headers.ListID != "Example <dev.example.org>" || s.Headers.ListPostAddress() != "dev@example.org" ||
		s.Headers.ListUnsubscribe == "" || s.Headers.ResentFrom == "" {
		t.Fatalf("%+v", s)
	}
	for _, v := range []string{"NO", "<https://example.org/list>", "<mailto:dev@example.org%0abcc:evil@example.org>", "<mailto:bad>", "<mailto:dev@example.org,evil@example.org>"} {
		if got := (mail.MessageHeaders{ListPost: v}).ListPostAddress(); got != "" {
			t.Fatalf("%q -> %q", v, got)
		}
	}
}
