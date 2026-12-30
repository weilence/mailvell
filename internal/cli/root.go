// Package cli serves the standalone, non-interactive Mailvell commands.
package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/profile"
)

type profileSource func() (profile.Profile, error)

// Build a fresh command tree for every invocation so flags and account
// selectors never carry over to the next caller.
func newRoot(args []string, out io.Writer, source profileSource) *cobra.Command {
	root := group("mailvell", "本地邮件查询")
	root.Long = "Mailvell · 本地邮件查询\n在桌面应用的「设置 → 邮件隐私」启用命令行访问并逐账户授权。\n查询不联网，不改变已读状态。本地未命中不能证明服务器上不存在。"
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(*cobra.Command, error) error { return errUsage })
	root.SetOut(out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{}, args...))
	root.PersistentFlags().BoolP("help", "h", false, "查看当前命令帮助")
	root.SetHelpTemplate("{{if .Long}}{{.Long}}{{else}}{{.Short}}{{end}}\n\n{{.UsageString}}")
	root.SetUsageTemplate(usageTemplate)
	root.SetHelpCommand(&cobra.Command{
		Use:   "help [命令…]",
		Short: "查看命令帮助",
		RunE: func(cmd *cobra.Command, args []string) error {
			target, rest, err := cmd.Root().Find(args)
			if err != nil || len(rest) != 0 {
				return errUsage
			}
			return target.Help()
		},
	})
	root.Version = "0.1.0"
	root.Flags().Bool("version", false, "显示版本")
	root.SetVersionTemplate("mailvell {{.Version}}\n")
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "显示版本",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "mailvell", cmd.Root().Version)
			return err
		},
	})
	root.AddCommand(newAccountCmd(source), newFolderCmd(source), newMailCmd(source), newSkillsCmd(), newInstallSkillsCmd())
	return root
}

func group(name, short string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Args:  privateArgs(cobra.NoArgs),
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
}

const usageTemplate = `用法 {{with .Parent}}{{.CommandPath}} {{end}}{{.Use}}{{if and .HasAvailableSubCommands (eq .Use .Name)}} <子命令>{{end}} [选项]
{{if .HasAvailableSubCommands}}
子命令{{range .Commands}}{{if or .IsAvailableCommand (eq .Name "help")}}
  {{rpad .Name .NamePadding}} {{.Short}}{{end}}{{end}}

运行 {{.CommandPath}} <子命令> --help 查看详细用法。
{{end}}
选项
{{.Flags.FlagUsages}}`
