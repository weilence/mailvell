package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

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

func (a *app) newHTMLView(allow bool, proxy mc.ImageProxySettings) (*mygo.WebView, error) {
	if a.mainWin == nil || a.mainWin.raw() == nil {
		return nil, errors.New("native HTML preview is unavailable")
	}
	return mailhtml.NewView(a.mainWin.raw(), allow, proxy)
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
