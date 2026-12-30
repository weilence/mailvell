// Package cli serves the standalone, non-interactive Mailvell commands.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/vault"
)

const help = `mailvell · 本地邮件查询
  account list              已授权账户
  folder list               本地文件夹
  mail list                 本地收件箱
  mail search <关键词>       搜索本地摘要和已索引正文
  mail read <ID>            读取本地纯文本，支持 --offset 和 --max-chars
  skills [get <名称>]       查看内嵌指南
  install-skills [--project] [--target codex|claude|all]
  version                   版本

查询选项
  --account ID或邮箱地址     限定账户
  --json                    输出 JSON

邮件选项
  --from / --to / --subject 发件人、收件人、主题包含指定文字
  --folder 角色或目录ID      限定文件夹
  --unread --has-attachment 仅未读、仅已知含附件
  --after YYYY-MM-DD        从该日开始（本地时间）
  --before YYYY-MM-DD       截至该日之前
  --limit N --cursor 游标    分页，每页默认 20 封，最多 100 封

请在桌面应用的「设置 → 邮件隐私」启用命令行访问并逐账户授权。
查询不联网，不改变已读状态。本地未命中不能证明服务器上不存在。
`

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
	machine := slices.Contains(args, "--json")
	if err := execute(ctx, args, out, profile.Default); err != nil {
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

type options struct {
	from, to, subject, id                  string
	offset, maxChars                       int
	command, account, folder, text, cursor string
	after, before                          *int64
	limit                                  int
	unread, attachments, json              bool
}

func execute(ctx context.Context, args []string, out io.Writer, root func() (profile.Profile, error)) error {
	printText := func(s string) error { _, err := fmt.Fprint(out, s); return err }
	if len(args) == 0 || args[0] == "help" || (len(args) == 1 && (args[0] == "mail" || args[0] == "folder" || args[0] == "account")) || slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return printText(help)
	}
	fs := flag.NewFlagSet("mailvell", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch args[0] {
	case "version", "--version":
		if len(args) != 1 {
			return errUsage
		}
		return printText("mailvell 0.1.0\n")
	case "skills":
		if len(args) == 1 {
			return printText("search  查询本地邮件、选择账户和翻页\nread    安全读取缓存正文和分段续读\n")
		}
		if slices.Equal(args[1:], []string{"get", "read"}) {
			return printText(readGuide)
		}
		if slices.Equal(args[1:], []string{"get", "search"}) {
			return printText(searchGuide)
		}
		return errUsage
	case "install-skills":
		project := fs.Bool("project", false, "")
		target := fs.String("target", "all", "")
		if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
			return errUsage
		}
		base := "."
		if !*project {
			var err error
			base, err = os.UserHomeDir()
			if err != nil {
				return errInstall
			}
		}
		paths, err := install(base, *target)
		if errors.Is(err, errUsage) {
			return err
		}
		if err != nil {
			return errInstall
		}
		return printText(strings.Join(paths, "\n") + "\n")
	}
	if len(args) < 2 {
		return errUsage
	}
	o := options{command: args[0] + " " + args[1]}
	args = args[2:]
	fs.StringVar(&o.account, "account", "", "")
	fs.BoolVar(&o.json, "json", false, "")
	var after, before string
	switch o.command {
	case "account list", "folder list":
	case "mail read":
		if len(args) == 0 || !strings.HasPrefix(args[0], "m_") {
			return errUsage
		}
		o.id = args[0]
		args = args[1:]
		fs.IntVar(&o.offset, "offset", 0, "")
		fs.IntVar(&o.maxChars, "max-chars", 10000, "")
		fs.Bool("offline", true, "仅本地读取")
	case "mail list", "mail search":
		fs.StringVar(&o.from, "from", "", "")
		fs.StringVar(&o.to, "to", "", "")
		fs.StringVar(&o.subject, "subject", "", "")
		fs.IntVar(&o.limit, "limit", 20, "")
		fs.StringVar(&o.cursor, "cursor", "", "")
		fs.StringVar(&o.folder, "folder", "", "")
		fs.StringVar(&after, "after", "", "")
		fs.StringVar(&before, "before", "", "")
		fs.BoolVar(&o.unread, "unread", false, "")
		fs.BoolVar(&o.attachments, "has-attachment", false, "")
		if o.command == "mail search" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			o.text = args[0]
			args = args[1:]
		}
	default:
		return errUsage
	}
	if fs.Parse(args) != nil {
		return errUsage
	}
	if o.command == "mail search" && o.text == "" && fs.NArg() == 1 {
		o.text = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return errUsage
	}
	if o.command == "mail search" && strings.TrimSpace(o.text+o.from+o.to+o.subject+after+before) == "" && !o.unread && !o.attachments {
		return errUsage
	}
	if o.id != "" && (o.offset < 0 || o.maxChars < 1 || o.maxChars > 100000) {
		return errUsage
	}
	if o.id == "" && strings.HasPrefix(o.command, "mail ") && (o.limit < 1 || o.limit > 100) {
		return errUsage
	}
	date := func(value string) (*int64, error) {
		if value == "" {
			return nil, nil
		}
		day, err := time.ParseInLocation(time.DateOnly, value, time.Local)
		if err != nil {
			return nil, errUsage
		}
		ts := day.Unix()
		return &ts, nil
	}
	var err error
	if o.after, err = date(after); err != nil {
		return err
	}
	if o.before, err = date(before); err != nil {
		return err
	}
	if o.before != nil && o.after != nil && *o.before <= *o.after {
		return errUsage
	}
	p, err := root()
	if err != nil {
		return err
	}
	return o.query(ctx, p, out)
}
