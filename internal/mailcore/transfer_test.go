package mailcore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/testutil"
)

func TestEncryptedAccountTransfer(t *testing.T) {
	src := device(t, &sharedRing{Secrets: testutil.Secrets{}})
	cfg, err := src.PutAccount(Config{}, sampleBox(), "incoming-secret", "outgoing-secret")
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Accounts[0]
	cfg, err = src.AddIdentity(cfg, account.Identity{Email: "alias@example.org", AccountID: a.ID, Outgoing: a.Outgoing}, "alias-secret")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "accounts")
	const password = "a long synthetic password"
	if err = src.ExportAccounts(cfg, file, password); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte(a.Email)) || bytes.Contains(data, []byte("secret")) {
		t.Fatal("unsealed export")
	}
	if _, err = ReadTransfer(file, "invalid"); err == nil {
		t.Fatal("bad password accepted")
	}
	tr, err := ReadTransfer(file, password)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Candidates(cfg)) != 0 {
		t.Fatal("duplicate import")
	}
	r := &sharedRing{Secrets: testutil.Secrets{}, reject: "alias-secret"}
	dst := device(t, r)
	selected := tr.Candidates(Config{})[0]
	if _, err = tr.Import(dst, Config{}, selected); err == nil || len(r.Secrets) != 0 {
		t.Fatal("partial import")
	}
	r.reject = ""
	next, err := tr.Import(dst, Config{}, selected)
	if err != nil || len(next.Identities) != 1 || len(next.Accounts) != 1 {
		t.Fatal(err)
	}
	got := next.Accounts[0]
	if got.ID == a.ID || got.Name != a.Name || got.ID != next.Identities[0].AccountID || r.Secrets[next.Identities[0].SecretKey()] != "alias-secret" || r.Secrets[got.SecretKey()] != "incoming-secret" {
		t.Fatal("invalid restored account")
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadTransfer(file, password); err == nil {
		t.Fatal("corrupt file accepted")
	}
}
