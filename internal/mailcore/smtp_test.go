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
