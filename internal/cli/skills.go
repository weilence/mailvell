package cli

import (
	"bytes"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
)

//go:embed skills/SKILL.md
var skill []byte

//go:embed skills/search.md
var searchGuide string

//go:embed skills/read.md
var readGuide string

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
