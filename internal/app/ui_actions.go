package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (a *app) switchMode(v string) {
	a.enterMode(v, "")
}

// enterMode switches the page and remembers where a form's Cancel returns.
// A dirty inline reply needs confirmation before leaving it behind.
func (a *app) enterMode(v, back string) {
	if a.Locked.Peek() {
		return
	}
	if a.Inline.Peek() != nil {
		a.askDiscardInline(func() { a.enterModeNow(v, back) })
		return
	}
	a.enterModeNow(v, back)
}

func (a *app) enterModeNow(v, back string) {
	a.stop()
	a.setStatus(statusPlain, "")
	a.back = back
	a.Mode.Set(v)
}

func (a *app) cancelForm() {
	if a.Locked.Peek() {
		return
	}
	a.enterMode(a.back, "")
}

// selectionChanged loads the chosen mail after guarding a dirty inline
// reply. Changing the selection away from the replied mail asks first and
// puts the highlight back until the user decides.
func (a *app) selectionChanged(k, prev key) {
	a.syncPicked(k)
	if inline := a.inlineComposer(); inline != nil && k != prev && k.UID != 0 && k != inline.Target {
		if inline.dirty() {
			a.Chosen.Set(prev)
			a.askDiscardInline(func() { a.Chosen.Set(k) })
			return
		}
		a.Inline.Set(nil)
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

func (a *app) confirmDiscardInline() {
	next := a.discardAction
	a.discardAction = nil
	a.Discard.Set(false)
	if inline := a.inlineComposer(); inline != nil {
		inline.Discard()
	}
	a.Inline.Set(nil)
	if next != nil {
		next()
	}
}
