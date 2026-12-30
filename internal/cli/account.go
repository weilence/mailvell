package cli

import (
	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/profile"
)

func newAccountCmd(source profileSource) *cobra.Command {
	cmd := group("account", "查看已授权账户")
	access := bindAccess(cmd, source)
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出已授权账户",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(c *cobra.Command, _ []string) error {
			return access.withAccounts(c, func(_ *profile.Session, accounts []account.Account, result *page) error {
				for _, a := range accounts {
					result.Items = append(result.Items, record{ID: a.ID, Email: a.Email})
				}
				return nil
			})
		},
	})
	return cmd
}
