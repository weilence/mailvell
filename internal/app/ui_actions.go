package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// selectionChanged loads the chosen mail. Read and navigation stay in the
// main window; an open compose window holds its own draft and never blocks
// browsing or changing the selection.
func (a *app) selectionChanged(k, prev key) {
	a.syncPicked(k)
	if a.resumeKey.UID != 0 {
		restored := a.resumeKey
		a.resumeKey = key{}
		if restored == k {
			return
		}
	}
	if k.UID != 0 && k != prev && (a.Message.Peek() == nil || prev.UID != 0) {
		if m := a.Message.Peek(); m != nil && a.Box.Peek().Key(m.Summary) == k {
			return
		}
		if a.Locked.Peek() {
			a.Message.Set(nil)
			return
		}
		a.read(k)
	}
}

func (a *app) saveFile(f mail.Attachment) {
	a.run("保存附件", true, func(ctx context.Context) (func(), error) {
		name := attachmentName(f.Name)
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存附件", DefaultPath: name})
		if err != nil || path == "" {
			return func() { a.setStatus(statusPlain, "") }, err
		}
		return nil, os.WriteFile(path, f.Data, 0600)
	})
}

func attachmentName(raw string) string {
	name := strings.TrimRight(strings.TrimSpace(filepath.Base(strings.ReplaceAll(raw, "\\", "/"))), ". ")
	if name == "" || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\/:\x00<>\"|?*\r\n") {
		return "attachment.bin"
	}
	return name
}

func (a *app) saveFiles(files []mail.Attachment) {
	a.run("保存附件", true, func(ctx context.Context) (func(), error) {
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择附件保存位置", Directory: true, CreateDirectories: true})
		if err != nil {
			return nil, err
		}
		if len(dirs) == 0 {
			return func() { a.setStatus(statusPlain, "") }, nil
		}
		for i, file := range files {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err := writeAttachment(dirs[0], file); err != nil {
				return nil, fmt.Errorf("已保存 %d/%d 个附件，请检查文件名、目录权限和可用空间", i, len(files))
			}
		}
		return func() { a.setStatus(statusPlain, fmt.Sprintf("已保存 %d 个附件", len(files))) }, nil
	})
}

// Reserve a new name atomically, including when two MIME parts share a name.
func writeAttachment(dir string, file mail.Attachment) error {
	name := attachmentName(file.Name)
	ext := filepath.Ext(name)
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
		}
		path := filepath.Join(dir, candidate)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.Write(file.Data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
		}
		return err
	}
}

// Saving a decision must survive navigation without interrupting active reads.
func (a *app) grantImages(k key, hash string) {
	item, ok := a.locate(k)
	const failed = "未能保存图片授权，仅本次打开有效"
	if !ok || a.disk == nil {
		a.setStatus(statusPlain, failed)
		return
	}
	window, disk, account := myui.Current(), a.disk, a.Box.Peek().Account
	a.imageWrites.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := disk.GrantImages(ctx, account, k.Folder, item, hash); err != nil {
			window.Post(func() {
				if a.Chosen.Peek() == k {
					a.setStatus(statusPlain, failed)
				}
			})
		}
	})
}

func (a *app) setTrackerSource(rule mc.TrackerSource, allow bool) {
	cfg := *a.Config.Peek()
	a.run("保存跟踪图片来源", true, func(ctx context.Context) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next, err := a.store.PutTrackerSource(cfg, rule, allow)
		if err != nil {
			return nil, err
		}
		return func() { a.Config.Set(&next) }, nil
	})
}

func (a *app) setImageSender(accountID, from string, allow bool) {
	cfg := *a.Config.Peek()
	a.run("保存远程图片例外", true, func(ctx context.Context) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next, err := a.store.PutImageSender(cfg, accountID, from, allow)
		if err != nil {
			return nil, err
		}
		return func() { a.Config.Set(&next) }, nil
	})
}

func (a *app) saveImageMode(id, mode string, external mc.ExternalResources, note *myui.Signal[string]) {
	cfg := *a.Config.Peek()
	a.runForm("保存远程图片模式", note, func(ctx context.Context) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next, err := a.store.PutResourceSettings(cfg, id, mode, external)
		if err != nil {
			return nil, err
		}
		return func() { a.Config.Set(&next); note.Set("已保存") }, nil
	})
}

func (a *app) saveImageProxy(settings mc.ImageProxySettings, note *myui.Signal[string]) {
	cfg := *a.Config.Peek()
	a.runForm("保存代理设置", note, func(ctx context.Context) (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next, err := a.store.PutImageProxy(cfg, settings)
		if err != nil {
			return nil, err
		}
		return func() { a.Config.Set(&next); note.Set("已保存") }, nil
	})
}
