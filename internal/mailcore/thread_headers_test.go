package mailcore

import "testing"

func TestParseThreadHeaders(t *testing.T) {
	raw := []byte("Message-ID: <child@example.org>\r\n" +
		"In-Reply-To: <invalid> <parent@example.org> <other@example.org>\r\n" +
		"References: <root@example.org>\r\n <parent@example.org>\r\n\r\n")
	got := parseThreadHeaders(raw)
	if !got.Thread.Complete || got.MessageID != "child@example.org" || got.Parent != "parent@example.org" || got.Thread.References != "root@example.org parent@example.org" {
		t.Fatal(got)
	}
	summary := Summary{MessageID: "envelope@example.org", Parent: "wrong@example.org"}
	summary.ApplyThreadHeaders(got)
	if summary.MessageID != got.MessageID || summary.Parent != got.Parent || summary.Thread != got.Thread {
		t.Fatal(summary)
	}
}

func TestThreadHeadersAbsentAndFailed(t *testing.T) {
	empty := parseThreadHeaders([]byte("\r\n"))
	if !empty.Thread.Complete || empty.MessageID != "" || empty.Parent != "" || empty.Thread.References != "" {
		t.Fatal(empty)
	}
	summary := Summary{MessageID: "fallback@example.org", Parent: "parent@example.org"}
	summary.ApplyThreadHeaders(empty)
	if summary.MessageID != "fallback@example.org" || summary.Parent != "parent@example.org" {
		t.Fatal(summary)
	}
	for _, bad := range [][]byte{nil, []byte("not a header\r\n\r\n")} {
		if got := parseThreadHeaders(bad); got.Thread.Complete {
			t.Fatal("invalid fetch must remain incomplete", got)
		}
	}
}
