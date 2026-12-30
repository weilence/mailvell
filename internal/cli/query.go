package cli

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
)

type queryAccess struct {
	source  profileSource
	account string
	json    bool
}

func bindAccess(cmd *cobra.Command, source profileSource) *queryAccess {
	a := &queryAccess{source: source}
	f := cmd.PersistentFlags()
	f.StringVar(&a.account, "account", "", "限定账户 ID 或邮箱地址")
	f.BoolVar(&a.json, "json", false, "输出 JSON")
	return a
}

// Only open the index for commands that actually need it.
func (o *queryAccess) withCache(cmd *cobra.Command, load func(*storage.Cache, []account.Account, *page) error) error {
	return o.withAccounts(cmd, func(s *profile.Session, accounts []account.Account, result *page) error {
		db, err := storage.OpenExisting(s.Cache, s.Keys, true)
		if err != nil {
			return err
		}
		defer db.Close()
		return load(db, accounts, result)
	})
}

// Keep results private until all selected grants have been checked again.
func (o *queryAccess) withAccounts(cmd *cobra.Command, load func(*profile.Session, []account.Account, *page) error) error {
	p, err := o.source()
	if err != nil {
		return err
	}
	s, err := p.OpenExisting()
	if err != nil {
		return err
	}
	defer s.Close()
	st := s.Store(s.Keys)
	cfg, err := st.Load()
	if err != nil {
		return err
	}
	var accounts []account.Account
	result := page{Items: []record{}}
	for _, a := range cfg.Accounts {
		if cfg.AllowsQuery(a) && (o.account == "" || o.account == a.ID || strings.EqualFold(o.account, a.Email)) {
			accounts = append(accounts, a)
		}
	}
	if len(accounts) == 0 || (o.account != "" && len(accounts) != 1) {
		return errDenied
	}
	if err := load(s, accounts, &result); err != nil {
		return err
	}
	// Discard results if the desktop revoked or replaced a mailbox during I/O.
	current, err := st.Load()
	if err != nil {
		return err
	}
	for _, a := range accounts {
		updated, ok := current.AccountByID(a.ID)
		if !ok || !current.AllowsQuery(updated) || mc.GrantFor(updated) != mc.GrantFor(a) {
			return errDenied
		}
	}
	if err = cmd.Context().Err(); err != nil {
		return err
	}
	return result.write(cmd.OutOrStdout(), o.json)
}
