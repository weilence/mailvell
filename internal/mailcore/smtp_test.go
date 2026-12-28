package mailcore

import (
	"bytes"
	"net/mail"
	"testing"
)

func TestBuildMessage(t *testing.T) {
	i := Identity{Name: "Wei", Email: "me@example.net"}
	d := Draft{To: "alice@example.org", Cc: "Bob <bob@example.org>", Bcc: "private@example.net", Subject: "测试", Body: "Hello", InReplyTo: "original@example.net"}
	raw, recipients, err := BuildMessage(i, d)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(recipients) != 3 || msg.Header.Get("Bcc") != "" || msg.Header.Get("From") != "\"Wei\" <me@example.net>" || msg.Header.Get("In-Reply-To") != "<original@example.net>" {
		t.Fatalf("wrong envelope: %v %v", recipients, msg.Header)
	}
	d.Subject = "test\r\nBcc: victim@example.org"
	if _, _, err = BuildMessage(i, d); err == nil {
		t.Fatal("header injection accepted")
	}
}

func TestBuildMessagePreservesReferenceChain(t *testing.T) {
	d := Draft{To: "reader@example.org", Subject: "Re: Topic", Body: "reply", InReplyTo: "parent@example.org",
		References: "root@example.org earlier@example.org"}
	raw, _, err := BuildMessage(Identity{Email: "me@example.org"}, d)
	if err != nil {
		t.Fatal(err)
	}
	got := parseHeaders(raw)
	if got.Parent != "parent@example.org" || got.Thread.References != "root@example.org earlier@example.org parent@example.org" {
		t.Fatal(got)
	}
	d.References = "root@example.org\r\nBcc: evil@example.org"
	if _, _, err := BuildMessage(Identity{Email: "me@example.org"}, d); err == nil {
		t.Fatal("injected header accepted")
	}
}
