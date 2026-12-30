package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/storage"
)

// loadThread reads the other bodies for a thread without marking
// them read or superseding the currently selected message's normal read.
func (a *app) loadThread(parent context.Context, keys []key, deliver func(key, *mail.Message, error)) {
	a.readThread(parent, keys, deliver, false)
}

func (a *app) loadCachedThread(parent context.Context, keys []key, deliver func(key, *mail.Message, error)) {
	a.readThread(parent, keys, deliver, true)
}

func (a *app) readThread(parent context.Context, keys []key, deliver func(key, *mail.Message, error), localOnly bool) {
	b := a.Box.Peek()
	items := make([]mail.Summary, 0, len(keys))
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
		post := func(item mail.Summary, m *mail.Message, err error) {
			if m != nil {
				m.Summary.Preview = codec.PreviewText(m.Body)
				m.Summary.HasAttachments = len(m.Attachments) > 0
			}
			k := key{Box: account.ID, Folder: folder, Validity: item.Validity, UID: uint32(item.UID)}
			window.Post(func() {
				current := a.Box.Peek()
				if parent.Err() != nil || current.Folder != folder || storage.Scope(current.Account) != storage.Scope(account) {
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
		var missing []mail.Summary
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
			if localOnly {
				post(item, nil, errors.New("没有可用的本地正文"))
				continue
			}
			missing = append(missing, item)
		}
		if len(missing) == 0 {
			return
		}
		session, err := client.Backend(account).Open(ctx)
		if err == nil {
			defer session.Close()
			delivered := 0
			err = session.ReadMessages(ctx, folder, missing, func(item mail.Summary, m mail.Message, err error) {
				delivered++
				if err != nil {
					post(item, nil, err)
					return
				}
				if cache != nil {
					m.BodyHash, err = cache.PutReadBody(ctx, account, folder, item, m.Raw, false)
					m.Summary.Cached = err == nil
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

// Scrolling can reveal several cards while the selected body is loading.
// Persist each receipt without cancelling that read or locking the window.
func (a *app) threadSeen(k key) {
	b := a.Box.Peek()
	i := b.Find(k)
	if i < 0 || b.Items[i].Seen || a.Locked.Peek() || a.disk == nil || a.operations == nil {
		return
	}
	ac, folder, item := b.Account, b.Folder, b.Items[i]
	window, queue := ui.Current(), a.operations
	a.warmReads.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := queue.Enqueue(ctx, ac, folder, item, storage.ActionSeen, "true")
		if err == nil {
			queue.Kick()
		}
		window.Post(func() {
			next := *a.Box.Peek()
			if storage.Scope(next.Account) != storage.Scope(ac) {
				return
			}
			if err != nil {
				a.setStatus(statusPlain, "已读状态保存失败 · "+err.Error())
				return
			}
			if next.Folder != folder || item.IMAP != nil || ac.Protocol() != account.IMAP {
				for id := range a.cache {
					if id[0] == ac.ID && (id[1] == folder || item.IMAP != nil || ac.Protocol() != account.IMAP) {
						delete(a.cache, id)
					}
				}
			}
			if at := next.Find(k); at >= 0 && !next.Items[at].Seen && a.applySeen(&next, k, next.Items[at], true) {
				a.publish(&next)
			}
		})
	})
}
