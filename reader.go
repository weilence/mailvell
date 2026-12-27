package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (a *app) reader() {
	scroll := ui.NewScrollState()
	a.readerScroll = scroll
	// A background download for another message must not reset the scroll
	// position or close the recipient details of the open message.
	type selection struct {
		box   *mailbox
		key   key
		item  mc.Summary
		found bool
	}
	selected := ui.NewMemoFunc(func() selection {
		b, k := a.box.Get(), a.chosen.Get()
		item, ok := resolveSelection(b, a.search.Get(), a.picked.Get(), a.message.Get(), k)
		return selection{b, k, item, ok}
	}, func(x, y selection) bool {
		return x.key == y.key && x.found == y.found && x.item == y.item && slices.Equal(x.box.Folders, y.box.Folders)
	})
	pane := ui.Column().Style(full, s.PaddingX(18), s.PaddingY(12), s.Gap(12))
	size := pane.Size()
	pane.Children(func() {
		ui.Dynamic(func() {
			if len(a.config.Get().Accounts) == 0 {
				ui.Text("欢迎使用 Mailvell").Style(a.heading())
				ui.Text("添加邮箱即可收发邮件，还可以为它添加独立发件身份。").Style(a.muted(), wide)
				ui.PrimaryButton("添加邮箱").OnClick(func() { a.switchMode("添加邮箱") })
				return
			}
			current := selected.Get()
			b, k := current.box, current.key
			if !current.found {
				ui.Text("选择一封邮件").Style(a.heading())
				ui.Text("Ctrl + N  写邮件     Ctrl + R  刷新").Style(a.muted())
				return
			}
			r := current.item
			m := a.message.Get()
			inline := a.inline.Get()
			ready := m != nil && b.key(m.Summary) == k
			a.toolbar(size, b, r, ready)
			ui.Divider()
			ui.ScrollView().TrackScroll(scroll).Style(wide, grow).Children(func() {
				ui.Column().Style(wide, s.Gap(14)).Children(func() {
					if inline != nil && inline.target == k {
						inline.inlineView()
						ui.Divider()
					}
					ui.Text(title(r.Subject)).Style(a.heading(), wide).Selectable()
					ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Text(r.From).Style(grow, s.FontWeight(s.Bold)).Selectable()
						ui.Text(r.Date.Local().Format("2006-01-02 15:04")).Style(a.muted())
					})
					a.recipients(r)
					ui.Divider()
					if !ready {
						ui.DynamicOn(func() bool { return a.status.Get() == "读取邮件…" }, func(loading bool) {
							if loading {
								ui.Text("正在读取正文…").Style(a.muted())
								return
							}
							ui.Button("读取正文").Disabled(a.locked).OnClick(func() { a.read(k) })
						})
						return
					}
					for _, file := range m.Attachments {
						ui.Button("另存为 · " + file.Name).Style(s.MaxWidth(s.Fill)).Tooltip(file.Name).OnClick(func() { a.saveFile(file) })
					}
					ui.Text(m.Body).Style(wide, a.font(16)).Selectable()
				})
			})
		})
	})
}

func (a *app) recipients(r mc.Summary) {
	if r.To == "" && r.Cc == "" {
		return
	}
	expanded := ui.NewSignal(false)
	ui.Row().Style(wide, s.Align(s.Center)).Children(func() {
		ui.Text(func() string {
			if expanded.Get() {
				return "收件详情"
			}
			if r.To == "" {
				return "抄送  " + r.Cc
			}
			return "收件人  " + r.To
		}).Style(a.muted(), grow, s.MaxLines(1))
		ui.Button(func() string {
			if expanded.Get() {
				return "收起"
			}
			return "详情"
		}).Style(flat, a.muted()).OnClick(func() { expanded.Set(!expanded.Peek()) })
	})
	ui.Show(expanded.Get, func() {
		if r.To != "" {
			ui.Text("收件人  "+r.To).Style(wide, a.muted()).Selectable()
		}
		if r.Cc != "" {
			ui.Text("抄送  "+r.Cc).Style(wide, a.muted()).Selectable()
		}
	})
}

func markLabel(seen bool) string {
	if seen {
		return "标为未读"
	}
	return "标为已读"
}

func canMove(b *mailbox) bool {
	return slices.ContainsFunc(b.Folders, func(f mc.Folder) bool { return f.Selectable && f.Name != b.Folder })
}

func (a *app) moveMenu(menu *ui.Menu, b *mailbox, k key) {
	labels := folderLabels(b.Folders)
	for _, f := range b.Folders {
		if f.Selectable && f.Name != b.Folder {
			menu.Item(labels[f.Name]).OnClick(func() { a.move(k, f.Name, "") })
		}
	}
}

func (a *app) toolbar(size ui.Reader[ui.Size], b *mailbox, r mc.Summary, ready bool) {
	k := b.key(r)
	act := func(v string) {
		if a.chosen.Peek() != k {
			return
		}
		switch v {
		case "回复", "全部回复":
			a.replyInline(v)
		case "转发":
			a.forwardMessage()
		}
	}
	ui.Row().Disabled(a.locked).Style(wide, s.Align(s.Center), s.Gap(2)).Children(func() {
		iconAction(folderIcons["归档"], "归档邮件").OnClick(func() { a.moveChosen("", "archive") })
		iconAction(folderIcons["已删除"], "移至废纸篓").OnClick(func() { a.moveChosen("", "trash") })
		ui.MenuButton("移动到", func(menu *ui.Menu) {
			a.moveMenu(menu, b, k)
		}).Style(flat).Disabled(!canMove(b))
		ui.Button(markLabel(r.Seen)).Style(flat).OnClick(func() { a.toggleSeen(k) })
		ui.Row().Style(grow)
		ui.Button("").Label("回复").Style(flat).Disabled(!ready).OnClick(func() { act("回复") }).Children(func() {
			ui.Icon(replyIcon).Style(s.FontSize(16))
			ui.Text("回复")
		})
		ui.DynamicOn(func() bool { return size.Get().Width < 560 }, func(compact bool) {
			actions := []string{"全部回复", "转发"}
			if compact {
				ui.MenuButton("更多", func(menu *ui.Menu) {
					for _, v := range actions {
						menu.Item(v).OnClick(func() { act(v) })
					}
				}).Style(flat).Disabled(!ready)
				return
			}
			for _, v := range actions {
				ui.Button(v).Style(flat).Disabled(!ready).OnClick(func() { act(v) })
			}
		})
	})
}
