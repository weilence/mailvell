package codec

import (
	"bytes"
	"net/mail"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	mailmodel "github.com/weilence/mailvell/internal/mail"
)

func TestDraftRoundTrip(t *testing.T) {
	from := account.Identity{Name: "发件人", Email: "sender@example.org"}
	file := mailmodel.Attachment{Name: "附件.bin", Data: []byte{0, 1, 2, 127, 255}}
	draft := mailmodel.Draft{
		To: "reader@example.org", Bcc: "private@example.org", Subject: "答复：会议",
		Body: "第一行\r\n第二行", InReplyTo: "parent@example.org",
		Attachments: []mailmodel.Attachment{file},
	}
	raw, recipients, err := BuildMessage(from, draft)
	if err != nil {
		t.Fatal(err)
	}
	if len(recipients) != 2 || recipients[1] != draft.Bcc || bytes.Contains(raw, []byte(draft.Bcc)) {
		t.Fatal("blind recipient must appear only in the envelope")
	}
	var summary mailmodel.Summary
	summary.ApplyHeaders(ParseHeaders(raw))
	msg, err := DecodeMessage(summary, raw)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Summary.MessageID == "" || msg.Summary.Parent != draft.InReplyTo ||
		msg.Summary.Subject != draft.Subject || msg.Body != draft.Body {
		t.Fatalf("unexpected decoded headers or body: %+v %q", msg.Summary, msg.Body)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != file.Name ||
		!bytes.Equal(msg.Attachments[0].Data, file.Data) {
		t.Fatal("attachment did not round trip")
	}
}

func TestBuildMessage(t *testing.T) {
	i := account.Identity{Name: "Wei", Email: "me@example.net"}
	d := mailmodel.Draft{To: "alice@example.org", Cc: "Bob <bob@example.org>", Bcc: "private@example.net", Subject: "测试", Body: "Hello", InReplyTo: "original@example.net"}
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
	d := mailmodel.Draft{To: "reader@example.org", Subject: "Re: Topic", Body: "reply", InReplyTo: "parent@example.org",
		References: "root@example.org earlier@example.org"}
	raw, _, err := BuildMessage(account.Identity{Email: "me@example.org"}, d)
	if err != nil {
		t.Fatal(err)
	}
	got := ParseHeaders(raw)
	if got.Parent != "parent@example.org" || got.Thread.References != "root@example.org earlier@example.org parent@example.org" {
		t.Fatal(got)
	}
	d.References = "root@example.org\r\nBcc: evil@example.org"
	if _, _, err := BuildMessage(account.Identity{Email: "me@example.org"}, d); err == nil {
		t.Fatal("injected header accepted")
	}
}
