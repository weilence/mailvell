package drafts

import (
	"testing"

	"github.com/weilence/mailvell/internal/account"
)

func TestSignaturesAndMode(t *testing.T) {
	ac := account.Account{ID: "work", Email: "work@example.org", SentFolder: "Sent"}
	identity := ac.DefaultSender()
	accountBase := AccountSignature(ac)
	senderBase := SenderSignature(identity)
	if accountBase == "" || senderBase == "" {
		t.Fatal("signatures must be non-empty")
	}
	altered := ac
	altered.SentFolder = "Archive/Sent"
	if AccountSignature(altered) == accountBase {
		t.Fatal("account signature ignored the sent-folder change")
	}
	alteredID := identity
	alteredID.Email = "alias@example.org"
	if SenderSignature(alteredID) == senderBase {
		t.Fatal("sender signature ignored the address change")
	}
	for _, mode := range []string{"写邮件", "回复", "全部回复", "转发"} {
		if got := NormalizeMode(mode); got != mode {
			t.Errorf("NormalizeMode(%q) = %q", mode, got)
		}
	}
	if got := NormalizeMode("未知"); got != "写邮件" {
		t.Errorf("unknown mode normalized to %q", got)
	}
}
