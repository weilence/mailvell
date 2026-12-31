package app

import (
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

func (c *composer) localDraft() view.LocalDraft {
	accountID := c.account.ID
	if ac, _, ok := c.senderSelection(); ok {
		accountID = ac.ID
	}
	return view.LocalDraft{
		ID: c.Editor.ID(), Target: c.Target, Source: c.source, Mode: c.Mode,
		AccountID: accountID, Parked: c.parked, Subject: c.Subject.Peek(), To: c.To.Peek(),
	}
}

func (a *app) publishLocalDrafts() {
	var list []view.LocalDraft
	for _, c := range a.composers {
		if c.Editor.ID() != "" && !c.Editor.Finished() && (c.parked || c.dirty()) {
			list = append(list, c.localDraft())
		}
	}
	a.LocalDrafts.Set(list)
}

// Opening a saved draft from the sidebar must not replace an unrelated
// in-progress reply. Use the existing standalone editor in that case.
func (a *app) openLocalDraft(id string) {
	if a.Locked.Peek() || id == "" {
		return
	}
	for _, c := range a.composers {
		if c.Editor.ID() != id || c.Editor.Finished() || c.Sending.Peek() {
			continue
		}
		if !c.parked {
			if c.win != nil && !c.win.IsDestroyed() {
				c.win.Focus()
			} else if c.Inline && a.Chosen.Peek() != c.Target {
				c.popOut()
			}
			return
		}
		summary, found := a.locate(c.Target)
		if a.InlineDraft.Peek() == nil && a.Chosen.Peek() == c.Target && found && c.localDraft().Matches(a.Box.Peek(), summary) {
			c.showInline()
		} else {
			c.popOut()
		}
		return
	}
}

func (c *composer) showInline() {
	a := c.app
	c.Context = a.Win
	if c.parked {
		c.parked = false
		a.publishLocalDrafts()
	}
	a.InlineDraft.Set(&view.InlineDraft{Target: c.Target, Form: c.Form, Actions: c.formActions(), Close: c.requestClose, PopOut: c.popOut, Leave: c.leaveInline})
}

// Keep the same editor and draft ID through a quick switch, even while the
// previous save is still queued. No send operation is created by navigation.
func (c *composer) leaveInline() {
	if c.closed || !c.Inline || c.parked || c.Sending.Peek() {
		return
	}
	if !c.dirty() {
		c.windowClosed()
		return
	}
	a := c.app
	if a.disk == nil || a.draftService == nil || a.draftService.Closed() || c.SaveError.Peek() != "" || c.source.Scope != storage.Scope(c.account) {
		c.popOut()
		return
	}
	c.parked = true
	a.InlineDraft.Set(nil)
	c.Editor.Flush()
	a.publishLocalDrafts()
}
