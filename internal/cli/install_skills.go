package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func newInstallSkillsCmd() *cobra.Command {
	var project bool
	var target string
	cmd := &cobra.Command{
		Use:   "install-skills",
		Short: "安装 AI 入口技能，默认安装到用户目录",
		Args:  privateArgs(cobra.NoArgs),
		RunE: func(c *cobra.Command, _ []string) error {
			base := "."
			if !project {
				var err error
				base, err = os.UserHomeDir()
				if err != nil {
					return errInstall
				}
			}
			paths, err := install(base, target)
			if errors.Is(err, errUsage) {
				return err
			}
			if err != nil {
				return errInstall
			}
			_, err = fmt.Fprintln(c.OutOrStdout(), strings.Join(paths, "\n"))
			return err
		},
	}
	cmd.Flags().BoolVar(&project, "project", false, "安装到当前项目")
	cmd.Flags().StringVar(&target, "target", "all", "选择 codex、claude 或 all")
	return cmd
}

// Install only our own entry file. Refuse to overwrite customized skills.
func install(base string, target string) ([]string, error) {
	dirs := []string{".agents", ".claude"}
	switch target {
	case "codex":
		dirs = dirs[:1]
	case "claude":
		dirs = dirs[1:]
	case "all":
	default:
		return nil, errUsage
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var paths []string
	for _, d := range dirs {
		dir := filepath.Join(d, "skills", "mailvell")
		path := filepath.Join(dir, "SKILL.md")
		if err := root.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
		f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if errors.Is(err, os.ErrExist) {
			b, e := root.ReadFile(path)
			if e != nil || !bytes.Equal(b, skill) {
				return nil, errors.New("已有不同的 Mailvell 技能文件，已保留原文件")
			}
		} else if err != nil {
			return nil, err
		} else {
			_, err = f.Write(skill)
			if err = errors.Join(err, f.Close()); err != nil {
				root.Remove(path)
				return nil, err
			}
		}
		paths = append(paths, filepath.Join(base, path))
	}
	return paths, nil
}
