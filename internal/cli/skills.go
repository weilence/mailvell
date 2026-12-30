package cli

import (
	_ "embed"
	"io"

	"github.com/spf13/cobra"
)

//go:embed skills/SKILL.md
var skill []byte

//go:embed skills/search.md
var searchGuide string

//go:embed skills/read.md
var readGuide string

func newSkillsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills [子命令]",
		Short: "列出内嵌指南",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(c *cobra.Command, _ []string) error {
			_, err := io.WriteString(c.OutOrStdout(), "search  查询本地邮件、选择账户和翻页\nread    安全读取缓存正文和分段续读\n")
			return err
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "get <名称>",
		Short: "查看 search 或 read 指南",
		Args:  privateArgs(cobra.ExactArgs(1)),
		RunE: func(c *cobra.Command, args []string) error {
			var guide string
			switch args[0] {
			case "search":
				guide = searchGuide
			case "read":
				guide = readGuide
			default:
				return errUsage
			}
			_, err := io.WriteString(c.OutOrStdout(), guide)
			return err
		},
	})
	return cmd
}
