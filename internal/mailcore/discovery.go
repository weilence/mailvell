package mailcore

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/roaming"
	"github.com/zalando/go-keyring"
)

type mailboxLister interface{ MailboxKeys() ([]string, error) }

func (Keyring) MailboxKeys() ([]string, error) { return roaming.List() }

func shared(key string) bool {
	return strings.HasPrefix(key, "imap:r1-") || strings.HasPrefix(key, "smtp:r1-")
}

func (Keyring) Delete(id string) error {
	if shared(id) {
		return roaming.Delete(id)
	}
	return keyring.Delete(service, id)
}

func (Keyring) Get(id string) (string, error) {
	if shared(id) {
		return roaming.Get(id)
	}
	return keyring.Get(service, id)
}

func (Keyring) Set(id, secret string) error {
	if shared(id) {
		return roaming.Set(id, secret)
	}
	return keyring.Set(service, id, secret)
}

// Only the connection identity is discoverable. Both directions use the same
// reference so a partially synchronized pair cannot be mixed with another.
type mailboxRef struct {
	ID, Email          string
	Incoming, Outgoing account.Endpoint
}

func reference(a account.Account, id string) string {
	b, _ := json.Marshal(mailboxRef{id, a.Email, a.Incoming, a.Outgoing})
	return "r1-" + hex.EncodeToString(b)
}

func Discoverable(a account.Account) bool {
	return shared(a.SecretKey()) && a.IMAPCredential == a.SMTPCredential && a.Grant.ID == ""
}

func (s Store) Discover(c Config) ([]account.Account, error) {
	r, ok := s.Secrets.(mailboxLister)
	if !ok || s.Keys.IsPlain() {
		return nil, roaming.ErrUnavailable
	}
	keys, err := r.MailboxKeys()
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, k := range keys {
		have[k] = true
	}
	var out []account.Account
	for k := range have {
		id, ok := strings.CutPrefix(k, "imap:")
		if !ok || !shared(k) || !have["smtp:"+id] || len(id) > 16384 {
			continue
		}
		b, err := hex.DecodeString(id[3:])
		var m mailboxRef
		if err != nil || json.Unmarshal(b, &m) != nil || len(m.ID) != 32 || account.ValidateEmail(m.Email) != nil || m.Incoming.Validate() != nil || m.Outgoing.Validate() != nil {
			continue
		}
		if slices.ContainsFunc(c.Accounts, func(a account.Account) bool { return strings.EqualFold(a.Email, m.Email) }) {
			continue
		}
		a := account.Account{Email: m.Email, Incoming: m.Incoming, Outgoing: m.Outgoing, IMAPCredential: id, SMTPCredential: id}
		if reference(a, m.ID) != id {
			continue
		}
		if p, ok := account.LookupPreset(m.Email); ok && p.Outgoing == m.Outgoing {
			a.ServerSaves = p.ServerSaves
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b account.Account) int { return strings.Compare(a.Email, b.Email) })
	return out, nil
}

// Keep references stable when replacing passwords. Endpoint changes require
// a new pair and must never redirect the other device to a different server.
func (s Store) preparePair(a *account.Account, old account.Account, in, out *string) error {
	r, ok := s.Secrets.(mailboxLister)
	if !ok || s.Keys.IsPlain() || (*in == "" && *out == "") {
		return nil
	}
	if Discoverable(old) && old.Email == a.Email && old.Incoming == a.Incoming && old.Outgoing == a.Outgoing {
		a.IMAPCredential, a.SMTPCredential = old.IMAPCredential, old.SMTPCredential
		return nil
	}
	if _, err := r.MailboxKeys(); err != nil {
		if errors.Is(err, roaming.ErrUnavailable) && !Discoverable(old) {
			return nil
		}
		return err
	}
	var err error
	if *in == "" {
		*in, err = s.Secrets.Get(old.SecretKey())
		if err != nil {
			return err
		}
	}
	if *out == "" {
		*out, err = s.Secrets.Get(old.DefaultSender().SecretKey())
		if err != nil {
			return err
		}
	}
	if *in == "" || *out == "" {
		return roaming.ErrMissing
	}
	id := reference(*a, NewID())
	if len(id) > 16370 {
		return errors.New("邮箱连接信息过长")
	}
	a.IMAPCredential, a.SMTPCredential = id, id
	return nil
}

// A signed app can list an empty keychain but lack permission to add
// synchronizable items. Only retry a cleanly rolled-back write. Never detach
// an existing shared account or downgrade an unrelated keychain failure.
func (s Store) commitMailbox(before, next Config, index int, writes ...credentialWrite) (Config, error) {
	saved, err := s.commit(before, next, writes...)
	a := &next.Accounts[index]
	if err != roaming.ErrUnavailable || !Discoverable(*a) || (index < len(before.Accounts) && Discoverable(before.Accounts[index])) {
		return saved, err
	}
	a.IMAPCredential, a.SMTPCredential = NewID(), NewID()
	writes[0].key = a.SecretKey()
	writes[1].key = a.DefaultSender().SecretKey()
	return s.commit(before, next, writes...)
}

type VerifyPair func(context.Context, account.Preset, string, string) error

func (s Store) Restore(ctx context.Context, c Config, a account.Account, verify VerifyPair) (Config, error) {
	candidates, err := s.Discover(c)
	if err != nil {
		return c, err
	}
	if !slices.Contains(candidates, a) {
		return c, errors.New("邮箱已添加或凭证已变化，请重新查找")
	}
	in, err := s.Secrets.Get(a.SecretKey())
	if err != nil {
		return c, err
	}
	out, err := s.Secrets.Get(a.DefaultSender().SecretKey())
	if err != nil {
		return c, err
	}
	if in == "" || out == "" {
		return c, roaming.ErrMissing
	}
	if err = verify(ctx, account.Preset{Incoming: a.Incoming, Outgoing: a.Outgoing}, in, out); err != nil {
		return c, err
	}
	if err = ctx.Err(); err != nil {
		return c, err
	}
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	if current, exists, e := s.loadExisting(); e != nil {
		return c, e
	} else if exists {
		c = current
	}
	for _, other := range c.Accounts {
		if strings.EqualFold(other.Email, a.Email) {
			return c, errors.New("此邮箱已添加")
		}
	}
	next := c
	a.ID = NewID()
	next.Accounts = append(slices.Clone(c.Accounts), a)
	if err = s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}
