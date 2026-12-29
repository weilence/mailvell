package mailcore

import (
	"net/smtp"
	"testing"
)

func TestSMTPLoginAuth(t *testing.T) {
	a := loginAuth{user: "test", password: "code"}
	if _, _, err := a.Start(&smtp.ServerInfo{}); err == nil {
		t.Fatal("cleartext login")
	}
	if method, _, err := a.Start(&smtp.ServerInfo{TLS: true}); err != nil || method != "LOGIN" {
		t.Fatal(err)
	}
	for _, want := range []string{"test", "code"} {
		if got, err := a.Next(nil, true); err != nil || string(got) != want {
			t.Fatal("wrong response")
		}
	}
	if _, err := a.Next(nil, true); err == nil {
		t.Fatal("extra challenge")
	}
}
