package cli

import (
	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
)

func isDraftFolder(f mail.Folder) bool {
	return f.DisplayRole() == mail.RoleDrafts || mail.SystemRole(f.Name) == mail.RoleDrafts
}

func newFolderCmd(source profileSource) *cobra.Command {
	cmd := group("folder", "查看本地文件夹")
	access := bindAccess(cmd, source)
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出本地文件夹",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(c *cobra.Command, _ []string) error {
			return access.withCache(c, func(db *storage.Cache, accounts []account.Account, result *page) error {
				for _, a := range accounts {
					folders, err := db.Folders(c.Context(), a)
					if err != nil {
						return err
					}
					for _, f := range folders {
						if !f.Selectable || isDraftFolder(f) {
							continue
						}
						result.Items = append(result.Items, record{ID: f.Name, Account: a.ID, Name: f.Display, Role: f.DisplayRole()})
					}
				}
				return nil
			})
		},
	})
	return cmd
}
