package mailcore

import (
	"errors"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/weilence/mailvell/internal/account"
)

const (
	ImageStrict = "strict"
	ImageSmart  = "smart"
	ImageAll    = "all"
)

// Unknown settings must never grant network access.
func (c Config) ImageMode(id string) string {
	mode := c.ImageModes[id]
	if id != "" && (mode == ImageSmart || mode == ImageAll) {
		if _, ok := c.AccountByID(id); ok {
			return mode
		}
	}
	return ImageStrict
}

type ExternalResources struct{ Styles, Fonts bool }

func (s Store) PutResourceSettings(c Config, id, mode string, external ExternalResources) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		next = latest
	}
	if _, ok := next.AccountByID(id); !ok || id == "" {
		return c, errors.New("找不到要设置的邮箱")
	}
	next.External = maps.Clone(next.External)
	if external == (ExternalResources{}) {
		delete(next.External, id)
	} else {
		if next.External == nil {
			next.External = make(map[string]ExternalResources)
		}
		next.External[id] = external
	}
	next.ImageModes = maps.Clone(next.ImageModes)
	switch mode {
	case ImageStrict:
		delete(next.ImageModes, id)
	case ImageSmart, ImageAll:
		if next.ImageModes == nil {
			next.ImageModes = make(map[string]string)
		}
		next.ImageModes[id] = mode
	default:
		return c, errors.New("远程图片模式无效")
	}
	if err := s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}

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

// TrackerSource only exempts an already authorized image from tracker checks.
type TrackerSource struct {
	AccountID, Sender, Host string
}

func TrackerHost(host string) string { return strings.TrimSuffix(strings.ToLower(host), ".") }

var trackerHostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func ValidTrackerHost(host string) bool {
	return len(host) <= 253 && trackerHostPattern.MatchString(host)
}

func (c Config) TrackerHosts(id, sender string) []string {
	var hosts []string
	if id == "" || sender == "" {
		return nil
	}
	for _, rule := range c.TrackerSources {
		if rule.AccountID == id && rule.Sender == sender && ValidTrackerHost(rule.Host) {
			hosts = append(hosts, rule.Host)
		}
	}
	return hosts
}

func (s Store) PutTrackerSource(c Config, rule TrackerSource, allow bool) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	next := c
	if latest, exists, err := s.loadExisting(); err != nil {
		return c, err
	} else if exists {
		next = latest
	}
	if allow {
		if _, ok := next.AccountByID(rule.AccountID); !ok || rule.AccountID == "" || rule.Sender == "" || ImageSenderAddress(rule.Sender) != rule.Sender || !ValidTrackerHost(rule.Host) {
			return c, errors.New("跟踪图片来源无效")
		}
	}
	next.TrackerSources = slices.Clone(next.TrackerSources)
	next.TrackerSources = slices.DeleteFunc(next.TrackerSources, func(r TrackerSource) bool { return r == rule })
	if allow {
		next.TrackerSources = append(next.TrackerSources, rule)
	}
	if err := s.saveUnlocked(next); err != nil {
		return c, err
	}
	return next, nil
}
