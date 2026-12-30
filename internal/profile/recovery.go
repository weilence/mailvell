package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/vault"
)

// RecoverLocked runs only under the desktop and exclusive storage locks. An
// empty source starts fresh. A selected archive is never opened for writing.
func (p Profile) RecoverLocked(source string) (string, error) {
	if p.Plain() || p.Empty() || !p.Other().Empty() || len(p.dirs()) != 2 {
		return "", errors.New("当前存储状态不支持重新开始，请检查存储目录和未完成的迁移")
	}
	if err := p.checkDirs(); err != nil {
		return "", err
	}
	if _, err := vault.UnlockExisting(p.Config, p.Ring); !errors.Is(err, vault.ErrLocked) {
		if err == nil {
			return "", errors.New("原数据已可解锁，请重试打开")
		}
		return "", err
	}
	parent := filepath.Dir(p.Config)
	stage, err := os.MkdirTemp(parent, ".recovery-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	next := Profile{Config: filepath.Join(stage, "config"), Cache: filepath.Join(stage, "cache"), Ring: p.Ring}
	var keys *vault.Keys
	if source == "" {
		keys, err = vault.Create(next.Config, p.Ring)
		if err != nil {
			return "", errors.New("无法创建并验证新密钥，请检查系统凭证服务后重试")
		}
		defer func() {
			if keys != nil {
				_ = keys.DiscardNewKey(p.Ring)
			}
		}()
	} else {
		for _, name := range []string{"config", "cache"} {
			dir := filepath.Join(source, name)
			info, e := os.Lstat(dir)
			if e != nil || !info.IsDir() {
				return "", errors.New("请选择同时包含 config 和 cache 的 Mailvell 备份目录")
			}
			if e = os.CopyFS(filepath.Join(stage, name), os.DirFS(dir)); e != nil {
				return "", errors.New("无法复制备份，请检查文件权限和可用空间")
			}
		}
		if err = filepath.WalkDir(stage, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return os.Chmod(path, 0700)
			}
			if !entry.Type().IsRegular() {
				return errors.New("备份包含链接或特殊文件，已停止恢复")
			}
			return os.Chmod(path, 0600)
		}); err != nil {
			return "", err
		}
		keys, err = vault.UnlockExisting(next.Config, p.Ring)
		if err != nil {
			return "", errors.New("无法解锁所选备份，请先恢复与备份匹配的系统钥匙串主密钥")
		}
		if _, err = next.Store(keys).Load(); err != nil {
			return "", errors.New("备份中的账户配置无法读取")
		}
		if id, e := next.Pending(keys); e != nil || id != "" {
			return "", errors.New("备份存在未完成的存储切换，无法恢复")
		}
		if _, e := os.Lstat(filepath.Join(next.Config, "retire")); !errors.Is(e, os.ErrNotExist) {
			return "", ErrPending
		}
	}
	var db *storage.Cache
	if source == "" {
		db, err = storage.OpenCurrent(next.Cache, keys)
	} else {
		db, err = storage.OpenExisting(next.Cache, keys, false)
	}
	if err != nil {
		return "", errors.New("无法准备本地邮件数据库，请检查备份版本及磁盘空间")
	}
	if err = db.Close(); err != nil {
		return "", err
	}
	if err = os.MkdirAll(filepath.Dir(p.Cache), 0700); err != nil {
		return "", err
	}
	archive, err := os.MkdirTemp(parent, "backup-"+time.Now().Format("20060102-150405")+"-")
	if err != nil {
		return "", err
	}
	// Renames preserve every file including the WAL. Never delete a directory
	// that has held original data, even if rolling back an interrupted swap fails.
	type move struct{ from, to string }
	var moved []move
	for _, m := range []move{
		{p.Cache, filepath.Join(archive, "cache")},
		{p.Config, filepath.Join(archive, "config")},
		{next.Cache, p.Cache},
		{next.Config, p.Config},
	} {
		if _, e := os.Lstat(m.from); errors.Is(e, os.ErrNotExist) && (m.from == p.Cache || m.from == p.Config) {
			continue
		}
		if err = os.Rename(m.from, m.to); err != nil {
			for i := len(moved) - 1; i >= 0; i-- {
				undo := moved[i]
				if e := os.Rename(undo.to, undo.from); e != nil {
					return "", fmt.Errorf("还原目录失败，请保留本机目录及备份 %s：%w", archive, e)
				}
			}
			_ = os.Remove(archive)
			return "", fmt.Errorf("无法切换本地目录，原数据已保留。请检查目录权限和磁盘位置：%w", err)
		}
		moved = append(moved, m)
	}
	keys = nil // the published profile now owns its key
	return archive, nil
}
