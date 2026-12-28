package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mailcache"
)

// Text clipboards cannot represent arbitrary 8-bit MIME or embedded NULs.
// Preserve every byte in those messages with a reversible Base64 envelope.
func mimeClipboard(raw []byte) (string, string) {
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return base64.StdEncoding.EncodeToString(raw), "原始 MIME 含非 UTF-8 或二进制数据，已按 Base64 复制"
	}
	return string(raw), "已复制原始 MIME"
}

func (a *app) copyMIME(k key) {
	item, ok := a.locate(k)
	if !ok {
		return
	}
	a.copySerial++
	id, selected := a.copySerial, a.Chosen.Peek()
	window, disk, client, account := a.Win, a.disk, a.client, a.Box.Peek().Account
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var raw []byte
		var err error
		if disk != nil {
			raw, err = disk.Body(ctx, account, k.Folder, item)
		}
		if err != nil || len(raw) == 0 {
			raw, err = client.PeekRaw(ctx, account, k.Folder, item)
		}
		text, notice := mimeClipboard(raw)
		window.Post(func() {
			// A thread menu can target a collapsed sibling. Only a change of
			// selection or a newer copy request supersedes this operation.
			if id != a.copySerial || a.Chosen.Peek() != selected || mailcache.Scope(a.Box.Peek().Account) != mailcache.Scope(account) {
				return
			}
			if _, ok := a.locate(k); !ok {
				return
			}
			if err != nil || text == "" {
				window.AddToast(ui.Toast{ID: "copy-mime", Title: "无法读取原始 MIME，请检查连接和邮件大小"})
				return
			}
			window.WriteClipboardThen(text, func(writeErr error) {
				if writeErr != nil {
					notice = "写入剪贴板失败，请重试"
				}
				window.AddToast(ui.Toast{ID: "copy-mime", Title: notice})
			})
		})
	}()
}
