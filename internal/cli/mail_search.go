package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

func newMailSearchCmd(access *queryAccess) *cobra.Command {
	var filters mailFilters
	cmd := &cobra.Command{
		Use:   "search [关键词]",
		Short: "搜索本地摘要和已索引正文，至少提供一个关键词或筛选条件",
		Args:  privateArgs(cobra.MaximumNArgs(1)),
		RunE: func(c *cobra.Command, args []string) error {
			q := &filters.query
			if len(args) == 1 {
				q.Text = args[0]
			}
			if strings.TrimSpace(q.Text+q.From+q.To+q.Subject+filters.after+filters.before) == "" && !q.Unread && !q.HasAttachment {
				return errUsage
			}
			return filters.run(c, access)
		},
	}
	filters.bind(cmd)
	return cmd
}
