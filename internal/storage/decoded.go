package storage

import (
	"bytes"
	"container/list"
	"context"
	"slices"
	"sync"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

// Limit both the number of retained MIME trees and their decoded payload.
// A single large attachment must not displace the entire working set.
const (
	decodedEntries  = 32
	decodedBytes    = 16 << 20
	maxDecodedEntry = 2 << 20
)

type decodedKey struct {
	scope, folder, hash string
	validity, uid       uint32
}

type decodedEntry struct {
	key     decodedKey
	message mail.Message
	size    int
}

type decodedLRU struct {
	mu    sync.Mutex
	items map[decodedKey]*list.Element
	order list.List
	size  int
}

func (l *decodedLRU) get(k decodedKey) (mail.Message, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.items[k]
	if e == nil {
		return mail.Message{}, false
	}
	l.order.MoveToFront(e)
	return e.Value.(decodedEntry).message, true
}

// Keep only decoded content. The current summary and image authorization
// are taken from the authoritative row on every open, including hits.
func (l *decodedLRU) add(k decodedKey, m mail.Message) bool {
	size := len(m.HTML) + len(m.Body)
	for _, a := range m.Attachments {
		size += len(a.Name) + cap(a.Data) + 64
	}
	for cid, data := range m.InlineImages {
		size += len(cid) + cap(data) + 64
	}
	if size > maxDecodedEntry {
		return false
	}
	m.Summary = mail.Summary{}
	m.RemoteImagesAllowed = false
	m.Raw = nil
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.items == nil {
		l.items = make(map[decodedKey]*list.Element)
	}
	if e := l.items[k]; e != nil {
		l.order.MoveToFront(e)
		return true
	}
	for l.order.Len() >= decodedEntries || l.size+size > decodedBytes {
		old := l.order.Remove(l.order.Back()).(decodedEntry)
		delete(l.items, old.key)
		l.size -= old.size
	}
	l.items[k] = l.order.PushFront(decodedEntry{k, m, size})
	l.size += size
	return true
}

func copyDecoded(m mail.Message) mail.Message {
	m.Attachments = slices.Clone(m.Attachments)
	for i := range m.Attachments {
		m.Attachments[i].Data = bytes.Clone(m.Attachments[i].Data)
	}
	if m.InlineImages != nil {
		images := make(map[string][]byte, len(m.InlineImages))
		for cid, data := range m.InlineImages {
			images[cid] = bytes.Clone(data)
		}
		m.InlineImages = images
	}
	return m
}

func (c *Cache) Message(ctx context.Context, a account.Account, folder string, s mail.Summary) (mail.Message, error) {
	c.files.Lock()
	k, allowed, err := c.bodyRef(ctx, a, folder, s)
	if err != nil {
		c.files.Unlock()
		return mail.Message{}, err
	}
	msg, hit := c.decoded.get(k)
	if hit {
		c.touch(ctx, k.hash)
		c.files.Unlock()
		msg = copyDecoded(msg)
	} else {
		raw, err := c.loadObject(ctx, k.hash)
		c.files.Unlock()
		if err != nil {
			return mail.Message{}, err
		}
		msg, err = codec.DecodeMessage(s, raw)
		if err != nil {
			return mail.Message{}, err
		}
		if c.decoded.add(k, msg) {
			msg = copyDecoded(msg)
		}
	}
	s.Cached = true
	msg.Summary = s
	msg.BodyHash = k.hash
	msg.RemoteImagesAllowed = allowed
	return msg, nil
}

// WarmMessage reads an immutable object without taking the foreground file
// lock, touching disk recency or repairing failures. Eviction may race us;
// a later open always rechecks the row and content hash.
func (c *Cache) WarmMessage(ctx context.Context, a account.Account, folder string, s mail.Summary) {
	if ctx.Err() != nil || !s.Cached || s.Size > maxDecodedEntry {
		return
	}
	k, _, err := c.bodyRef(ctx, a, folder, s)
	if err != nil {
		return
	}
	if _, ok := c.decoded.get(k); ok {
		return
	}
	path, err := c.path(k.hash)
	if err != nil || ctx.Err() != nil {
		return
	}
	raw, err := c.readObjectLimit(path, k.hash, maxDecodedEntry)
	if err != nil || ctx.Err() != nil || digest(raw) != k.hash {
		return
	}
	m, err := codec.DecodeMessage(s, raw)
	if err == nil && ctx.Err() == nil {
		c.decoded.add(k, m)
	}
}
