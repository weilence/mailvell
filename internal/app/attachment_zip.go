package app

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/weilence/mailvell/internal/mail"
)

func (a *app) saveAttachmentZIP(files []mail.Attachment) {
	a.run("打包附件", true, func(ctx context.Context) (func(), error) {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title: "打包保存为 ZIP", DefaultPath: "附件.zip", CreateDirectories: true,
			Filters: []mygo.FileFilter{{Name: "ZIP 压缩文件", Extensions: []string{"zip"}}},
		})
		if err != nil || path == "" {
			return func() { a.setStatus(statusPlain, "") }, err
		}
		if !strings.EqualFold(filepath.Ext(path), ".zip") {
			// Never overwrite a different file than the one confirmed by the picker.
			return nil, fmt.Errorf("请使用 .zip 扩展名")
		}
		if err := writeAttachmentZIP(ctx, path, files); err != nil {
			return nil, err
		}
		return func() { a.setStatus(statusPlain, fmt.Sprintf("已将 %d 个附件保存为 ZIP", len(files))) }, nil
	})
}

// Write beside the chosen destination so cancellation or a failed write never
// replaces an existing file with a partial archive.
func writeAttachmentZIP(ctx context.Context, path string, files []mail.Attachment) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mailvell-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	archive := zip.NewWriter(tmp)
	// Archive entries are always flat, with unique names even on case-insensitive volumes.
	used := make(map[string]bool, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := attachmentName(file.Name)
		name := base
		ext := filepath.Ext(base)
		for n := 2; used[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(base, ext), n, ext)
		}
		used[strings.ToLower(name)] = true
		entry, err := archive.Create(name)
		if err != nil {
			return err
		}
		for data := file.Data; len(data) > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := min(len(data), 128<<10)
			if _, err := entry.Write(data[:n]); err != nil {
				return err
			}
			data = data[n:]
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
