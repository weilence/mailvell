package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/vault"
)

var errMissing = errors.New("未找到可访问的邮件，请重新查询")
var errUncached = errors.New("正文未缓存，请在桌面应用中打开邮件后重试")
var errUsage = errors.New("参数有误，请运行 mailvell --help")
var errDenied = errors.New("请在桌面应用的「设置 → 邮件隐私」检查命令行授权")
var errCursor = errors.New("游标无效或查询范围已改变，请从第一页重新查询")
var errFolder = errors.New("没有匹配的本地文件夹或目标不唯一")
var errInstall = errors.New("无法安装技能，请检查目标目录权限和已有 SKILL.md")

type problem struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func describe(err error) problem {
	for _, e := range []struct {
		target error
		code   string
	}{
		{storage.ErrSchema, "storage_incompatible"}, {errMissing, "message_not_found"}, {errUncached, "body_not_cached"},
		{errUsage, "invalid_arguments"}, {errCursor, "invalid_cursor"}, {errFolder, "invalid_folder"}, {errDenied, "permission_denied"}, {errInstall, "install_failed"},
		{profile.ErrUninitialized, "profile_not_initialized"}, {vault.ErrLocked, "unlock_failed"}, {profile.ErrBusy, "storage_busy"}, {profile.ErrPending, "migration_pending"}, {context.Canceled, "canceled"},
	} {
		if errors.Is(err, e.target) {
			return problem{e.code, e.target.Error(), e.target == profile.ErrBusy}
		}
	}
	return problem{"storage_unavailable", "无法读取本地数据，请在桌面应用中检查存储状态", false}
}

func Run(ctx context.Context, args []string, out, stderr io.Writer) int {
	cmd, err := newRoot(args, out, profile.Default).ExecuteContextC(ctx)
	if err != nil {
		// Parsing may have stopped before reaching --json.
		machine, _ := cmd.Flags().GetBool("json")
		if !cmd.Flags().Changed("json") {
			for _, arg := range args {
				if arg == "--" {
					break
				}
				if arg == "--json" || arg == "--json=true" {
					machine = true
					break
				}
			}
		}
		p := describe(err)
		if machine {
			json.NewEncoder(stderr).Encode(map[string]problem{"error": p})
		} else {
			fmt.Fprintln(stderr, p.Message)
		}
		return 1
	}
	return 0
}

// Cobra argument errors can include user input. Keep the public error stable
// and never echo a private search term or message ID.
func privateArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return errUsage
		}
		return nil
	}
}
