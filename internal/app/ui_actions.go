package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/mailhtml"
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
	if k != prev && a.ReaderScroll != nil {
		a.ReaderScroll.ScrollTo(0, 0)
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

func (a *app) saveFile(f mc.Attachment) {
	a.run("保存附件", true, func(ctx context.Context) (func(), error) {
		name := filepath.Base(f.Name)
		if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, "\\/:\r\n") {
			name = "attachment.bin"
		}
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存附件", DefaultPath: name})
		if err != nil || path == "" {
			return func() { a.setStatus(statusPlain, "") }, err
		}
		return nil, os.WriteFile(path, f.Data, 0600)
	})
}

func (a *app) newReaderView(proxy mc.ImageProxySettings) (*mygo.WebView, error) {
	if a.mainWin == nil || a.mainWin.raw() == nil {
		return nil, errors.New("native HTML preview is unavailable")
	}
	return mailhtml.NewView(a.mainWin.raw(), proxy)
}

// Saving a decision must survive navigation without interrupting active reads.
func (a *app) grantImages(k key) {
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
		if err := disk.GrantImages(ctx, account, k.Folder, item); err != nil {
			window.Post(func() {
				if a.Chosen.Peek() == k {
					a.setStatus(statusPlain, failed)
				}
			})
		}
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
