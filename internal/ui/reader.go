package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) reader(groups *ui.Memo[[][]Row], jump *ui.Signal[*Key]) {
	scroll := ui.NewScrollState()
	v.state.ReaderScroll = scroll
	group := ui.NewMemoFunc(func() []Row {
		if v.state.Search.Get() != nil {
			return nil
		}
		return conversationFor(groups.Get(), v.state.Chosen.Get())
	}, nil)
	pane := ui.Column().Style(full, s.PaddingX(18), s.PaddingY(12), s.Gap(12))
	size := pane.Size()
	pane.Children(func() {
		ui.Show(func() bool { return len(group.Get()) > 1 }, func() {
			v.conversationReader(size, group, jump)
		}, func() {
			v.singleMessageReader(size, scroll)
		})
	})
}

func (v *View) singleMessageReader(size ui.Reader[ui.Size], scroll *ui.ScrollState) {
	// A background download for another message must not reset the scroll
	// position or close the recipient details of the open message.
	type selection struct {
		box   *Mailbox
		key   Key
		item  mc.Summary
		found bool
	}
	selected := ui.NewMemoFunc(func() selection {
		b, k := v.state.Box.Get(), v.state.Chosen.Get()
		item, ok := ResolveSelection(b, v.state.Search.Get(), v.state.Picked.Get(), v.state.Message.Get(), k)
		return selection{b, k, item, ok}
	}, func(x, y selection) bool {
		return x.key == y.key && x.found == y.found && x.item == y.item && slices.Equal(x.box.Folders, y.box.Folders)
	})
	ui.Dynamic(func() {
		if len(v.state.Config.Get().Accounts) == 0 {
			ui.Text("欢迎使用 Mailvell").Style(v.heading())
			ui.Text("添加邮箱即可收发邮件，还可以为它添加独立发件身份。").Style(v.muted(), wide)
			ui.PrimaryButton("添加邮箱").OnClick(func() {
				if v.actions.AddAccount != nil {
					v.actions.AddAccount()
				}
			})
			return
		}
		current := selected.Get()
		b, k := current.box, current.key
		if !current.found {
			ui.Text("选择一封邮件").Style(v.heading())
			ui.Text("Ctrl + N  写邮件     Ctrl + R  刷新").Style(v.muted())
			return
		}
		r := current.item
		m := v.state.Message.Get()
		if m != nil && b.Key(m.Summary) != k {
			m = nil
		}
		v.toolbar(size, b, r, m)
		ui.Divider()
		ui.ScrollView().TrackScroll(scroll).Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(14)).Children(func() {
				ui.Text(title(r.Subject)).Style(v.heading(), wide).Selectable()
				ui.Row().Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Text(r.From).Style(grow, s.FontWeight(s.Bold)).Selectable()
					ui.Text(r.Date.Local().Format("2006-01-02 15:04")).Style(v.muted())
				})
				v.recipients(r)
				ui.Divider()
				v.messageContent(k, m)
			})
		})
	})
}

func (v *View) messageContent(k Key, m *mc.Message) {
	if m == nil {
		ui.DynamicOn(func() bool {
			return v.state.Chosen.Get() == k && v.state.StatusKind.Get() == StatusReading
		}, func(loading bool) {
			if loading {
				ui.Text("正在读取正文…").Style(v.muted())
				return
			}
			ui.Button("读取正文").Disabled(v.state.Locked).OnClick(func() {
				if v.state.Chosen.Peek() != k {
					v.state.Chosen.Set(k)
				} else if v.actions.Read != nil {
					v.actions.Read(k)
				}
			})
		})
		return
	}
	for _, file := range m.Attachments {
		ui.Button("另存为 · " + file.Name).Style(s.MaxWidth(s.Fill)).Tooltip(file.Name).OnClick(func() {
			if v.actions.SaveAttachment != nil {
				v.actions.SaveAttachment(file)
			}
		})
	}
	ui.Text(m.Body).Style(wide, v.font(16)).Selectable()
}

func (v *View) recipients(r mc.Summary) {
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
		}).Style(v.muted(), grow, s.MaxLines(1))
		ui.Button(func() string {
			if expanded.Get() {
				return "收起"
			}
			return "详情"
		}).Style(flat, v.muted()).OnClick(func() { expanded.Set(!expanded.Peek()) })
	})
	ui.Show(expanded.Get, func() {
		if r.To != "" {
			ui.Text("收件人  "+r.To).Style(wide, v.muted()).Selectable()
		}
		if r.Cc != "" {
			ui.Text("抄送  "+r.Cc).Style(wide, v.muted()).Selectable()
		}
	})
}

func markLabel(seen bool) string {
	if seen {
		return "标为未读"
	}
	return "标为已读"
}

func canMove(b *Mailbox) bool {
	return slices.ContainsFunc(b.Folders, func(f mc.Folder) bool { return f.Selectable && f.Name != b.Folder })
}

func (v *View) moveMenu(menu *ui.Menu, b *Mailbox, k Key) {
	labels := FolderLabels(b.Folders)
	for _, f := range b.Folders {
		if f.Selectable && f.Name != b.Folder {
			menu.Item(labels[f.Name]).OnClick(func() {
				if v.actions.Move != nil {
					v.actions.Move(k, f.Name, "")
				}
			})
		}
	}
}

func (v *View) toolbar(size ui.Reader[ui.Size], b *Mailbox, r mc.Summary, m *mc.Message) {
	k := b.Key(r)
	act := func(action string) {
		if v.actions.Respond != nil {
			v.actions.Respond(k, m, action)
		}
	}
	ui.Row().Disabled(v.state.Locked).Style(wide, s.Align(s.Center), s.Gap(2)).Children(func() {
		iconAction(folderIcons["归档"], "归档邮件").OnClick(func() {
			if v.actions.Move != nil {
				v.actions.Move(k, "", "archive")
			}
		})
		iconAction(folderIcons["已删除"], "移至废纸篓").OnClick(func() {
			if v.actions.Move != nil {
				v.actions.Move(k, "", "trash")
			}
		})
		ui.MenuButton("移动到", func(menu *ui.Menu) {
			v.moveMenu(menu, b, k)
		}).Style(flat).Disabled(!canMove(b))
		ui.Button(markLabel(r.Seen)).Style(flat).OnClick(func() {
			if v.actions.SetSeen != nil {
				v.actions.SetSeen(k, !r.Seen)
			}
		})
		ui.Row().Style(grow)
		ui.Button("").Label("回复").Style(flat).Disabled(m == nil).OnClick(func() { act("回复") }).Children(func() {
			ui.Icon(replyIcon).Style(s.FontSize(16))
			ui.Text("回复")
		})
		ui.DynamicOn(func() bool { return size.Get().Width < 560 }, func(compact bool) {
			actions := []string{"全部回复", "转发"}
			if compact {
				ui.MenuButton("更多", func(menu *ui.Menu) {
					for _, action := range actions {
						menu.Item(action).OnClick(func() { act(action) })
					}
				}).Style(flat).Disabled(m == nil)
				return
			}
			for _, action := range actions {
				ui.Button(action).Style(flat).Disabled(m == nil).OnClick(func() { act(action) })
			}
		})
	})
}
