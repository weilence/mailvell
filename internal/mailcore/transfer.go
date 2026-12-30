package mailcore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"golang.org/x/crypto/scrypt"
)

const header = "Mailvell-Accounts-v1\n"
const maxTransfer = 8 << 20

type transferEntry struct {
	Mailbox            account.Account
	Incoming, Outgoing string
	Senders            []transferSender
}
type transferSender struct {
	Identity account.Identity
	Password string
}
type Transfer struct{ entries []transferEntry }

func transferCipher(password string, salt []byte) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(password), salt, 1<<16, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// ExportAccounts never copies local IDs, grants, cache policy or CLI permissions.
func (s Store) ExportAccounts(c Config, path, password string) error {
	if s.Keys.IsPlain() {
		return errors.New("请先开启本地加密")
	}
	if len([]rune(strings.TrimSpace(password))) < 12 {
		return errors.New("迁移密码至少需要 12 个字符")
	}
	var entries []transferEntry
	read := func(key string) (string, error) {
		value, err := s.Secrets.Get(key)
		if err != nil || value == "" {
			return "", errors.New("无法读取邮箱凭证，请检查系统钥匙串")
		}
		return value, nil
	}
	for _, a := range c.Accounts {
		if a.Grant.ID != "" {
			continue
		}
		in, err := read(a.SecretKey())
		if err != nil {
			return err
		}
		out, err := read(a.DefaultSender().SecretKey())
		if err != nil {
			return err
		}
		e := transferEntry{Mailbox: account.Account{Name: a.Name, Email: a.Email, Incoming: a.Incoming, Outgoing: a.Outgoing, SentFolder: a.SentFolder, ServerSaves: a.ServerSaves}, Incoming: in, Outgoing: out}
		for _, i := range c.Identities {
			if i.AccountID != a.ID {
				continue
			}
			secret, err := read(i.SecretKey())
			if err != nil {
				return err
			}
			i.ID, i.AccountID, i.Credential = "", "", ""
			i.Grant = oauth.Grant{}
			e.Senders = append(e.Senders, transferSender{i, secret})
		}
		entries = append(entries, e)
	}
	if len(entries) == 0 {
		return errors.New("没有可导出的密码登录邮箱")
	}
	plain, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	defer clear(plain)
	salt := make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return err
	}
	g, err := transferCipher(password, salt)
	if err != nil {
		return err
	}
	prefix := append([]byte(header), salt...)
	sealed := append(prefix, g.Seal(nil, nil, plain, prefix)...)
	if len(sealed) > maxTransfer {
		return errors.New("账户配置文件过大")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("无法创建文件，请选择未使用的文件名")
	}
	_, err = f.Write(sealed)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
		return errors.New("写入配置文件失败")
	}
	return nil
}

func ReadTransfer(path, password string) (*Transfer, error) {
	bad := errors.New("迁移密码不正确或配置文件损坏")
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开配置文件")
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return nil, bad
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTransfer+1))
	n := len(header) + 16
	if err != nil || len(b) > maxTransfer || len(b) <= n || string(b[:len(header)]) != header {
		return nil, bad
	}
	g, err := transferCipher(password, b[len(header):n])
	if err != nil {
		return nil, err
	}
	plain, err := g.Open(nil, nil, b[n:], b[:n])
	if err != nil {
		return nil, bad
	}
	defer clear(plain)
	var t Transfer
	if json.Unmarshal(plain, &t.entries) != nil {
		return nil, bad
	}
	for _, e := range t.entries {
		a := e.Mailbox
		if a.ID != "" || a.Grant != (oauth.Grant{}) || a.IMAPCredential != "" || a.SMTPCredential != "" || account.ValidateEmail(a.Email) != nil || a.Incoming.Validate() != nil || a.Outgoing.Validate() != nil || e.Incoming == "" || e.Outgoing == "" {
			return nil, bad
		}
		for _, x := range e.Senders {
			i := x.Identity
			if i.Grant != (oauth.Grant{}) || i.Outgoing.Validate() != nil || account.ValidateEmail(i.Email) != nil || x.Password == "" {
				return nil, bad
			}
		}
	}
	return &t, nil
}
func (t *Transfer) Candidates(c Config) []account.Account {
	var out []account.Account
	for _, e := range t.entries {
		if !slices.ContainsFunc(c.Accounts, func(a account.Account) bool { return strings.EqualFold(a.Email, e.Mailbox.Email) }) {
			out = append(out, e.Mailbox)
		}
	}
	return out
}

// Import one selected mailbox and all its independent senders atomically.
func (t *Transfer) Import(s Store, c Config, selected account.Account) (Config, error) {
	if s.Keys.IsPlain() {
		return c, errors.New("请先开启本地加密")
	}
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if current, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		c = current
	}
	if !slices.Contains(t.Candidates(c), selected) {
		return c, errors.New("邮箱已添加或不在文件中")
	}
	for _, e := range t.entries {
		if e.Mailbox != selected {
			continue
		}
		a := e.Mailbox
		a.ID = NewID()
		if err := s.preparePair(&a, account.Account{}, &e.Incoming, &e.Outgoing); err != nil {
			return c, err
		}
		next := c
		next.Accounts = append(slices.Clone(c.Accounts), a)
		next.Identities = slices.Clone(c.Identities)
		writes := []credentialWrite{{key: a.SecretKey(), secret: e.Incoming}, {key: a.DefaultSender().SecretKey(), secret: e.Outgoing}}
		for _, x := range e.Senders {
			i := x.Identity
			i.ID, i.AccountID, i.Credential = NewID(), a.ID, ""
			next.Identities = append(next.Identities, i)
			writes = append(writes, credentialWrite{key: i.SecretKey(), secret: x.Password})
		}
		return s.commitMailbox(c, next, len(next.Accounts)-1, writes...)
	}
	return c, errors.New("请选择要导入的邮箱")
}
