// Package profile manages the shared local storage layout and mode changes.
package profile

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/vault"
)

const plainDir = "plain-v1"
const switchFile = "switch-mode"

type Profile struct {
	Config, Cache string
	Ring          vault.Keyring
}

func Default() (Profile, error) {
	config, err := mc.DefaultConfigDir()
	if err != nil {
		return Profile{}, err
	}
	cache, err := storage.DefaultDir()
	return Profile{config, cache, mc.Keyring{}}, err
}
func (p Profile) ModePath() string { return filepath.Join(filepath.Dir(p.Config), "storage-mode") }
func (p Profile) Plain() bool      { return filepath.Base(p.Config) == plainDir }
func (p Profile) Other() Profile {
	name := plainDir
	if p.Plain() {
		name = vault.Directory
	}
	return Profile{filepath.Join(filepath.Dir(p.Config), name), filepath.Join(filepath.Dir(p.Cache), name), p.Ring}
}
func (p Profile) dirs() []string {
	if strings.EqualFold(p.Cache, p.Config) {
		return []string{p.Config}
	}
	return []string{p.Config, p.Cache}
}
func (p Profile) checkDirs() error {
	for _, dir := range p.dirs() {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("本地存储目录异常，已停止操作")
		}
	}
	return nil
}

func (p Profile) Empty() bool {
	for _, dir := range p.dirs() {
		entries, e := os.ReadDir(dir)
		if len(entries) != 0 || (e != nil && !errors.Is(e, os.ErrNotExist)) {
			return false
		}
	}
	return true
}
func (p Profile) Active() (Profile, error) {
	if err := p.checkDirs(); err != nil {
		return p, err
	}
	if err := p.Other().checkDirs(); err != nil {
		return p, err
	}
	data, err := os.ReadFile(p.ModePath())
	if errors.Is(err, os.ErrNotExist) {
		if !p.Other().Empty() && p.Empty() {
			return p, errors.New("缺少本地存储模式记录，请恢复配置目录")
		}
		return p, nil
	}
	if err != nil {
		return p, err
	}
	switch string(data) {
	case plainDir:
		if p.Other().Empty() && !p.Empty() {
			return p, vault.ErrLocked
		}
		return p.Other(), nil
	case vault.Directory:
		if p.Empty() && !p.Other().Empty() {
			return p, vault.ErrLocked
		}
		return p, nil
	default:
		return p, errors.New("本地存储模式记录损坏")
	}
}

func (p Profile) SelectMode() error {
	return vault.Plain().WriteFile(p.ModePath(), []byte(filepath.Base(p.Config)))
}

func (p Profile) Keys() (*vault.Keys, error) {
	if p.Plain() {
		return vault.Plain(), nil
	}
	return vault.Unlock(p.Config, p.Cache, p.Ring)
}

func (p Profile) Request(keys *vault.Keys) error {
	return keys.WriteFile(filepath.Join(p.Config, switchFile), []byte(mc.NewID()))
}

func (p Profile) Pending(keys *vault.Keys) (string, error) {
	data, err := keys.ReadFile(filepath.Join(p.Config, switchFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if _, err = hex.DecodeString(string(data)); err != nil || len(data) != 32 {
		return "", errors.New("存储切换请求无效")
	}
	return string(data), nil
}

func (p Profile) Cancel(id string) error {
	// Never leave partially decrypted mail after canceling a transfer.
	if dst := p.Other(); !dst.Empty() {
		if b, err := os.ReadFile(filepath.Join(dst.Config, "transfer-id")); err == nil && string(b) == "staging-"+id {
			if err = dst.removeCopy("staging-" + id); err != nil {
				return err
			}
		}
	}
	return os.Remove(filepath.Join(p.Config, switchFile))
}

func (p Profile) Store(keys *vault.Keys) mc.Store {
	st := mc.Store{Keys: keys, Secrets: p.Ring, Path: filepath.Join(p.Config, "mailboxes.json")}
	if p.Plain() {
		st.Secrets = vault.NewFileSecrets(p.Config)
	}
	return st
}

// Only remove an inactive copy made by this particular transfer. A separate
// random ID in each directory distinguishes it from an unrelated profile.
func (p Profile) removeCopy(id string) error {
	for _, dir := range p.dirs() {
		b, err := os.ReadFile(filepath.Join(dir, "transfer-id"))
		if errors.Is(err, os.ErrNotExist) {
			if _, e := os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
				continue
			}
		}
		if err != nil || string(b) != id {
			return errors.New("目标目录已有其他数据，已停止清理")
		}
	}
	for _, dir := range p.dirs() {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}
func (p Profile) mark(id string) error {
	for _, dir := range p.dirs() {
		if err := vault.Plain().WriteFile(filepath.Join(dir, "transfer-id"), []byte(id)); err != nil {
			return err
		}
	}
	return nil
}

// A single atomic mode change commits both directories. If interrupted after
// that change, finish retiring the previous copy before accepting new writes.
func (p Profile) Finish(keys *vault.Keys) error {
	path := filepath.Join(p.Config, "retire")
	data, err := keys.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(data) != 32 {
		return errors.New("迁移清理记录无效")
	}
	if err = p.mark("active-" + string(data)); err != nil {
		return err
	}
	if err = p.Other().removeCopy("previous-" + string(data)); err != nil {
		return err
	}
	return os.Remove(path)
}

func (p Profile) Migrate(from *vault.Keys, id string, progress func(int, int)) (err error) {
	dst := p.Other()
	if err = p.checkContents(); err != nil {
		return err
	}
	if !dst.Empty() {
		if err = dst.removeCopy("staging-" + id); err != nil {
			return err
		}
	}
	// A failed copy must never be selected on a later restart.
	var to *vault.Keys
	var staged []string
	committed := false
	defer func() {
		if !committed {
			for _, key := range staged {
				if e := dst.Ring.Delete(key); e != nil {
					err = errors.Join(err, errors.New("未能清理新建的钥匙串凭证"))
				}
			}
			err = errors.Join(err, to.DiscardNewKey(dst.Ring))
			for _, dir := range dst.dirs() {
				err = errors.Join(err, os.RemoveAll(dir))
			}
		}
	}()
	if err = dst.mark("staging-" + id); err != nil {
		return err
	}
	if dst.Plain() {
		to = vault.Plain()
	} else {
		to, err = vault.Create(dst.Config, dst.Ring)
		if err != nil {
			return err
		}
	}
	for _, name := range []string{"mailboxes.json", "layout.json", "session.json"} {
		b, e := from.ReadFile(filepath.Join(p.Config, name))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		path := filepath.Join(dst.Config, name)
		if e = to.WriteFile(path, b); e != nil {
			return e
		}
		got, e := to.ReadFile(path)
		if e != nil || !bytes.Equal(got, b) {
			return fmt.Errorf("文件校验失败 %s", name)
		}
	}
	if err = copyCredentials(p.Store(from), dst.Store(to), &staged); err != nil {
		return err
	}
	if err = storage.CopyCache(p.Cache, dst.Cache, from, to, progress); err != nil {
		return err
	}
	// Reopen through the same connection path used on ordinary startup.
	check, e := storage.OpenCurrent(dst.Cache, to)
	if e != nil {
		return e
	}
	if e = check.Close(); e != nil {
		return e
	}
	if err = p.mark("previous-" + id); err != nil {
		return err
	}
	if err = to.WriteFile(filepath.Join(dst.Config, "retire"), []byte(id)); err != nil {
		return err
	}
	if err = dst.SelectMode(); err != nil {
		return err
	}
	committed = true
	return nil
}

// Refuse to retire unrelated files, links or nested backups along with a
// managed profile. Nothing outside the two application directories is copied.
func (p Profile) checkContents() error {
	for _, dir := range p.dirs() {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if dir == path {
				return nil
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.Type()&os.ModeSymlink != 0 {
				return errors.New("存储目录中存在符号链接，无法安全迁移")
			}
			if d.Name() == ".DS_Store" && !d.IsDir() {
				return nil
			}
			if d.IsDir() && rel == "cache-v6" {
				return nil
			}
			rel = strings.TrimPrefix(rel, "cache-v6/")
			if d.IsDir() && (rel == "messages" || strings.HasPrefix(rel, "messages/")) {
				return nil
			}
			if !d.IsDir() {
				switch rel {
				case vault.CredentialsFile:
					if p.Plain() && dir == p.Config {
						return nil
					}
				case "mail.db", "mail.db-shm", "mail.db-wal", "mail.db-journal", "keyref", "mailboxes.json", "layout.json", "session.json", "discovery-seen", switchFile, "transfer-id":
					return nil
				}
				if strings.HasPrefix(rel, "messages/") && (strings.HasSuffix(rel, ".eml.zst") || strings.HasPrefix(d.Name(), ".mail-")) {
					return nil
				}
				if strings.HasPrefix(rel, ".sealed-") {
					return nil
				}
			}
			return errors.New("存储目录中有无法识别的文件，请先移出额外文件或备份")
		})
		if err != nil {
			return err
		}
	}
	return nil
}
