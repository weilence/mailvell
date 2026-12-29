package mailcore

import (
	"errors"
	"net/mail"
	"slices"
	"strings"

	"github.com/weilence/mailvell/internal/account"
)

// ImageSender is a user-granted privacy exception, not an assertion of
// authenticated identity. Scope each exception to one receiving account.
type ImageSender struct {
	AccountID string
	Address   string
}

// ImageSenderAddress accepts exactly one mailbox. Domain names are
// case-insensitive; the local part remains exact. Display names never match.
func ImageSenderAddress(from string) string {
	list, err := mail.ParseAddressList(from)
	if err != nil || len(list) != 1 {
		return ""
	}
	a := list[0].Address
	i := strings.LastIndexByte(a, '@')
	if i <= 0 || i == len(a)-1 {
		return ""
	}
	return a[:i+1] + strings.ToLower(a[i+1:])
}

func (c Config) AllowsRemoteImages(accountID, from string) bool {
	address := ImageSenderAddress(from)
	return accountID != "" && address != "" && slices.Contains(c.ImageSenders, ImageSender{AccountID: accountID, Address: address})
}

func (s Store) PutImageSender(c Config, accountID, from string, allow bool) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	address := ImageSenderAddress(from)
	if address == "" || accountID == "" {
		return c, errors.New("invalid image sender")
	}
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		next = latest
	}
	if allow && !slices.ContainsFunc(next.Accounts, func(a account.Account) bool { return a.ID == accountID }) {
		return c, errors.New("receiving account no longer exists")
	}
	rule := ImageSender{AccountID: accountID, Address: address}
	next.ImageSenders = slices.Clone(next.ImageSenders)
	next.ImageSenders = slices.DeleteFunc(next.ImageSenders, func(r ImageSender) bool { return r == rule })
	if allow {
		next.ImageSenders = append(next.ImageSenders, rule)
	}
	if err := s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}
