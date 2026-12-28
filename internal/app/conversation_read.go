package app

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// loadConversation reads the other bodies for a conversation without marking
// them read or superseding the currently selected message's normal read.
func (a *app) loadConversation(parent context.Context, keys []key, deliver func(key, *mc.Message, error)) {
	b := a.Box.Peek()
	items := make([]mc.Summary, 0, len(keys))
	for _, k := range keys {
		if i := b.Find(k); i >= 0 {
			items = append(items, b.Items[i])
		}
	}
	window, cache, client := ui.Current(), a.disk, a.client
	account, folder := b.Account, b.Folder
	go func() {
		ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
		defer cancel()
		post := func(item mc.Summary, m *mc.Message, err error) {
			if m != nil {
				m.Summary.Preview = mc.PreviewText(m.Body)
				m.Summary.HasAttachments = len(m.Attachments) > 0
			}
			k := key{Box: account.ID, Folder: folder, Validity: item.Validity, UID: uint32(item.UID)}
			window.Post(func() {
				current := a.Box.Peek()
				if parent.Err() != nil || current.Folder != folder || mailcache.Scope(current.Account) != mailcache.Scope(account) {
					return
				}
				i := current.Find(k)
				if i < 0 {
					return
				}
				if m != nil {
					summary := current.Items[i]
					summary.Cached = summary.Cached || m.Summary.Cached
					summary.Preview = m.Summary.Preview
					summary.HasAttachments = m.Summary.HasAttachments
					summary.Discussion = m.Summary.Discussion
					if summary != current.Items[i] {
						next := *current
						next.Items = slices.Clone(current.Items)
						next.Items[i] = summary
						a.publish(&next)
					}
				}
				deliver(k, m, err)
			})
		}
		var missing []mc.Summary
		for _, item := range items {
			if ctx.Err() != nil {
				return
			}
			if cache != nil {
				if message, err := cache.Message(ctx, account, folder, item); err == nil {
					post(item, &message, nil)
					continue
				}
			}
			missing = append(missing, item)
		}
		if len(missing) == 0 {
			return
		}
		session, err := client.NewSession(ctx, account)
		if err == nil {
			defer session.Close()
			delivered := 0
			err = session.ReadMessages(ctx, folder, missing, func(item mc.Summary, m mc.Message, err error) {
				delivered++
				if err != nil {
					post(item, nil, err)
					return
				}
				if cache != nil && cache.PutBody(ctx, account, folder, item, m.Raw) == nil {
					m.Summary.Cached = true
				}
				m.Raw = nil
				post(item, &m, nil)
			})
			missing = missing[delivered:]
		}
		if err != nil {
			for _, item := range missing {
				post(item, nil, err)
			}
		}
	}()
}
