package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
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
