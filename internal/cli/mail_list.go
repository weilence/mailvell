package cli

import "github.com/spf13/cobra"

func newMailListCmd(access *queryAccess) *cobra.Command {
	var filters mailFilters
	cmd := &cobra.Command{
		Use:   "list",
		Short: "列出本地邮件，默认查看收件箱",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(c *cobra.Command, _ []string) error {
			if filters.folder == "" {
				filters.folder = "inbox"
			}
			return filters.run(c, access)
		},
	}
	filters.bind(cmd)
	return cmd
}
