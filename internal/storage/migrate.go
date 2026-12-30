package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ncruces/go-sqlite3"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/vault"
)

// CopyCache runs with exclusive ownership of both profiles. Backup/Restore
// copies SQLite pages (including WAL changes) without exposing a key in a URI.
func CopyCache(src, dst string, from, to *vault.Keys, progress func(int, int)) error {
	if from == nil || to == nil || from.IsPlain() == to.IsPlain() {
		return errors.New("无效的存储模式")
	}
	// An earlier schema may have been retained alongside the active one.
	separate := filepath.Join(src, "cache-v6")
	if _, e := os.Lstat(separate); e == nil {
		if err := copyCacheDir(separate, filepath.Join(dst, "cache-v6"), from, to, progress); err != nil {
			return err
		}
		if _, e = os.Stat(filepath.Join(src, "mail.db")); errors.Is(e, os.ErrNotExist) {
			return nil
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return copyCacheDir(src, dst, from, to, progress)
}

func copyCacheDir(src, dst string, from, to *vault.Keys, progress func(int, int)) error {
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dst, "mail.db")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("目标数据库已存在")
	}
	source := filepath.Join(src, "mail.db")
	if info, err := os.Lstat(source); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("找不到完整的源数据库")
	}
	target := filepath.Join(dst, "mail.db")
	if err := copyDatabase(source, target, from, to); err != nil {
		return err
	}
	db, err := openDatabase(dst, to)
	if err != nil {
		return err
	}
	c := &Cache{db: db, root: dst, keys: to}
	defer c.Close()
	var result string
	if err = c.db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("目标数据库完整性检查失败")
	}
	rows, err := c.db.Query("SELECT hash FROM objects")
	if err != nil {
		return err
	}
	var hashes []string
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			rows.Close()
			return err
		}
		hashes = append(hashes, hash)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	original := &Cache{root: src, keys: from}
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, hash := range hashes {
		if i%20 == 0 && progress != nil {
			progress(i, len(hashes))
		}
		n, e := copyObject(original, c, hash)
		if e == nil {
			_, e = tx.Exec("UPDATE objects SET size=? WHERE hash=?", n, hash)
		}
		if e != nil {
			return fmt.Errorf("迁移原信失败 (%d/%d): %w", i+1, len(hashes), e)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return c.Close()
}

func copyDatabase(src, dst string, from, to *vault.Keys) error {
	encrypted, plain, keys := src, dst, from
	if from.IsPlain() {
		encrypted, plain, keys = dst, src, to
	}
	conn, err := sqlite3.Open(fileURI(encrypted) + "?vfs=adiantum")
	if err != nil {
		return err
	}
	if err = setDBKey(conn, keys); err == nil {
		if from.IsPlain() {
			err = conn.Restore("main", fileURI(plain))
		} else {
			err = conn.Backup("main", fileURI(plain))
		}
	}
	return errors.Join(err, conn.Close())
}

func copyObject(src, dst *Cache, hash string) (int, error) {
	path, err := src.path(hash)
	if err != nil {
		return 0, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > mail.MaxMessageSize+(1<<20) {
		return 0, errors.New("原信文件异常")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	label := "message/" + hash
	compressed, err := src.keys.Open(label, data)
	if err != nil {
		return 0, err
	}
	out, err := dst.path(hash)
	if err != nil {
		return 0, err
	}
	encoded := dst.keys.Seal(label, compressed)
	if err = writeAtomic(out, encoded); err != nil {
		return 0, err
	}
	raw, err := dst.readObjectLimit(out, hash, mail.MaxMessageSize)
	if err != nil {
		return 0, err
	}
	if digest(raw) != hash {
		return 0, errors.New("原信校验失败")
	}
	return len(encoded), nil
}
