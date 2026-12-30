package mailcore

import (
	"errors"
	"slices"

	"github.com/weilence/mailvell/internal/account"
)

// A grant follows a mailbox, never its credentials. Mode changes rotate
// credential references without changing the server or login.
type CLIGrant struct {
	ID, Email string
	Protocol  account.Protocol
	Incoming  account.Endpoint
}

func GrantFor(a account.Account) CLIGrant { return CLIGrant{a.ID, a.Email, a.Protocol(), a.Incoming} }

func (c Config) AllowsQuery(a account.Account) bool {
	return c.CLIEnabled && a.ID != "" && slices.Contains(c.CLIQuery, GrantFor(a))
}

// PutCLI updates only the selected grant (or the master switch for nil).
func (s Store) PutCLI(grant *CLIGrant, enable bool) (Config, error) {
	configWriteMu.Lock()
	defer configWriteMu.Unlock()
	c, err := s.Load()
	if err != nil {
		return Config{}, err
	}
	if grant == nil {
		c.CLIEnabled = enable
	} else {
		a, ok := c.AccountByID(grant.ID)
		if !ok || grant.ID == "" || GrantFor(a) != *grant || !c.CLIEnabled {
			return Config{}, errors.New("账户或命令行设置已变更，请重新打开设置")
		}
		c.CLIQuery = slices.DeleteFunc(c.CLIQuery, func(g CLIGrant) bool { return g.ID == grant.ID })
		if enable {
			c.CLIQuery = append(c.CLIQuery, *grant)
		}
	}
	return c, s.saveUnlocked(c)
}
