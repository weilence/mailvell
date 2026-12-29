package integration_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func TestLocalDelivery(t *testing.T) {
	t.Run("TLS", func(t *testing.T) { localDelivery(t, false) })
	t.Run("STARTTLS", func(t *testing.T) { localDelivery(t, true) })
}

func localDelivery(t *testing.T, start bool) {
	cap := imap.CapMove
	if start {
		cap = imap.CapUIDPlus
	}
	srv := imapmock.NewMemory(t, imap.CapSet{imap.CapIMAP4rev1: {}, cap: {}}, start, "INBOX", "Sent", "Archive", "Trash")
	ep := endpoint(t, srv.Addr, "user", start)
	a := account.Account{ID: "a", Email: "inbox@example.org", Incoming: ep}
	i := account.Identity{ID: "b", AccountID: a.ID, Email: "alias@example.net"}
	c := mc.Client{Secrets: testutil.Secrets{account.IdentitySecret(i.ID): "out", account.AccountSecret(a.ID): "test"}, Roots: srv.Roots}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	probe, transmitted := smtpSink(t, srv.TLS, start, "test")
	p := account.Preset{Incoming: ep, Outgoing: probe}
	if err := c.VerifyPreset(ctx, p, "test"); err != nil {
		t.Fatal(err)
	}
	if _, sent := <-transmitted; sent {
		t.Fatal("login probe sent a message")
	}
	if err := c.VerifyPreset(ctx, account.Preset{Incoming: ep}, "test"); err == nil {
		t.Fatal(err)
	}
	badSMTP, _ := smtpSink(t, srv.TLS, start, "other")
	p.Outgoing = badSMTP
	if err := c.VerifyPreset(ctx, p, "test"); err == nil || !strings.Contains(err.Error(), "发信登录失败") {
		t.Fatal("expected SMTP failure", err)
	}
	d := mail.Draft{To: "one@example.org", Bcc: "private@example.org", Subject: "测试", Body: "example", Attachments: []mail.Attachment{{Name: "文件.dat", Data: bytes.Repeat([]byte{42}, 123)}}}
	for _, folder := range []string{"", "missing"} {
		out, got := smtpSink(t, srv.TLS, start, "out")
		i.Outgoing = out
		i.SentFolder = folder
		res, err := c.Send(ctx, a, i, d)
		if !res.Accepted || (err != nil) != (folder != "") {
			t.Fatalf("folder %q accepted=%v err=%v", folder, res.Accepted, err)
		}
		wire := <-got
		if strings.Contains(wire, "private@") || !strings.Contains(wire, "alias@example.net") || !bytes.Contains(res.Raw, []byte("Bcc: private@")) {
			t.Fatal("incorrect SMTP or archive headers")
		}
		if folder == "" {
			if err = c.SaveSent(ctx, a, i, res.Raw); err != nil {
				t.Fatal(err)
			}
		}
		if folder != "" {
			i.SentFolder = "Sent"
			if err = c.SaveSent(ctx, a, i, res.Raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := c.List(ctx, a, "Sent", 0, 100)
	if err != nil || len(list) != 2 || !list[0].Seen {
		t.Fatal(list, err)
	}
	s := list[0]
	bad := s
	bad.Validity++
	if _, err = c.Read(ctx, a, "Sent", bad); err == nil {
		t.Fatal("stale read")
	}
	if err = c.Move(ctx, a, "Sent", bad, "Trash"); err == nil {
		t.Fatal("stale move")
	}
	if err = c.SetSeen(ctx, a, "Sent", s, false); err != nil {
		t.Fatal(err)
	}
	list, err = c.List(ctx, a, "Sent", 0, 1)
	if err != nil || len(list) != 1 || list[0].Seen {
		t.Fatal(list, err)
	}
	m, err := c.Read(ctx, a, "Sent", list[0])
	if err != nil || m.Body != "example" || len(m.Attachments) != 1 || m.Attachments[0].Name != "文件.dat" || !bytes.Equal(m.Attachments[0].Data, d.Attachments[0].Data) {
		t.Fatal(m, err)
	}
	list, err = c.List(ctx, a, "Sent", 0, 1)
	if err != nil || len(list) != 1 || list[0].Seen {
		t.Fatal("reading body changed the seen flag", list, err)
	}
	if err = c.SetSeen(ctx, a, "Sent", list[0], true); err != nil {
		t.Fatal(err)
	}
	if err = c.Move(ctx, a, "Sent", s, "Archive"); err != nil {
		t.Fatal(err)
	}
	list, err = c.List(ctx, a, "Archive", 0, 1)
	if err != nil || len(list) != 1 || !list[0].Seen {
		t.Fatal(list, err)
	}
}
