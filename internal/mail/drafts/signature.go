package drafts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/weilence/mailvell/internal/account"
)

// Origin records the account and sender saved with a local draft. Signatures
// let recovery detect deleted or modified configurations without applying a
// draft silently to another mailbox or identity.
type Origin struct {
	AccountID, SenderID         string
	AccountSignature, SenderSig string
}

// AccountSignature fingerprints the non-credential account fields that affect
// where a draft sends from and where its sent copy is archived.
func AccountSignature(a account.Account) string {
	b, _ := json.Marshal(struct {
		ID, Name, Email, SentFolder string
		ServerSaves                 bool
		Incoming, Outgoing          account.Endpoint
	}{a.ID, a.Name, a.Email, a.SentFolder, a.ServerSaves, a.Incoming, a.Outgoing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SenderSignature fingerprints the non-credential sender fields used by a
// draft.
func SenderSignature(i account.Identity) string {
	b, _ := json.Marshal(struct {
		ID, AccountID, Name, Email, SentFolder string
		ServerSaves                            bool
		Outgoing                               account.Endpoint
	}{i.ID, i.AccountID, i.Name, i.Email, i.SentFolder, i.ServerSaves, i.Outgoing})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NormalizeMode returns a supported compose mode, defaulting unknown or empty
// values to a new message.
func NormalizeMode(mode string) string {
	switch mode {
	case "写邮件", "回复", "全部回复", "回复至邮件列表", "转发":
		return mode
	}
	return "写邮件"
}
