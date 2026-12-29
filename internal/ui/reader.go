package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func (v *View) emptyReader() {
	ui.Text("选择一封邮件").Style(v.heading())
	ui.Text("Ctrl + N  写邮件     Ctrl + R  刷新").Style(v.muted())
}

func (v *View) fallbackReader(groups *ui.Memo[[][]Row], jump *ui.Signal[*Key]) {
	scroll := ui.NewScrollState()
	v.state.ReaderScroll = scroll
	group := ui.NewMemoFunc(func() []Row {
		if v.state.Search.Get() != nil {
			return nil
		}
		return threadFor(groups.Get(), v.state.Chosen.Get())
	}, nil)
	pane := ui.Column().Style(full, s.PaddingX(18), s.PaddingY(12), s.Gap(12))
	size := pane.Size()
	pane.Children(func() {
		ui.Show(func() bool { return len(group.Get()) > 1 }, func() {
			v.threadReader(size, group, jump)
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
	// Changing a sender exception should only replace the HTML preview.
	hasAccounts := ui.NewMemo(func() bool { return len(v.state.Config.Get().Accounts) > 0 })
	ui.Dynamic(func() {
		if !hasAccounts.Get() {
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
			v.emptyReader()
			return
		}
		r := current.item
		m := v.state.Message.Get()
		if m != nil && b.Key(m.Summary) != k {
			m = nil
		}
		v.managementToolbar(b, r)
		ui.Divider()
		ui.ScrollView().TrackScroll(scroll).Style(wide, grow).Children(func() {
			ui.Column().Style(wide, s.Gap(14), s.PaddingRight(mailScrollbarGutter)).Children(func() {
				ui.Text(title(r.Subject)).Style(v.heading(), wide).Selectable()
				v.singleMessageHeader(r)
				ui.Divider()
				v.messageContent(k, m)
				v.responseActions(size, b, r, m)
			})
		})
	})
}

// Reserve one line while reading, but keep fast cache hits silent.
// The timer belongs to this loading branch, including when a card folds.
func (v *View) bodyLoadingNotice() {
	label := ui.NewSignal("")
	ui.OnCleanup(ui.Current().After(250*time.Millisecond, func() { label.Set("正在读取正文…") }))
	ui.Text(label).Style(v.muted(), s.Height(func() float32 { return 22 * TextSizeScale(v.state.TextSize.Get()) }))
}

func (v *View) messageContent(k Key, m *mc.Message) {
	if m == nil {
		ui.DynamicOn(func() bool {
			return v.state.Chosen.Get() == k && v.state.StatusKind.Get() == StatusReading
		}, func(loading bool) {
			if loading {
				v.bodyLoadingNotice()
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
	if m.HTML != "" {
		ui.Text("HTML 预览不可用，显示纯文本").Style(v.muted())
	}
	v.plainBody(m.Body)
	if len(m.Attachments) > 0 {
		ui.Text(fmt.Sprintf("附件 · %d", len(m.Attachments))).Style(v.muted(), s.FontWeight(s.Bold))
		for _, file := range m.Attachments {
			ui.Row().Style(wide, s.Align(s.Center), s.Gap(8), s.Padding(9), s.Radius(8),
				s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
				ui.Icon(clipIcon).Style(v.muted(), s.FontSize(20))
				ui.Column().Style(grow, s.Gap(2)).Children(func() {
					ui.Text(file.Name).Style(wide, s.MaxLines(1), s.FontWeight(s.Bold)).Tooltip(file.Name)
					ui.Text(attachmentSize(len(file.Data))).Style(v.muted())
				})
				iconAction(offlineIcon, "另存为 · "+file.Name).OnClick(func() {
					if v.actions.SaveAttachment != nil {
						v.actions.SaveAttachment(file)
					}
				})
			})
		}
	}
}

func attachmentSize(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func avatarInitial(name string) string {
	words := strings.Fields(name)
	var initials []rune
	for _, word := range words {
		for _, ch := range word {
			if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
				initials = append(initials, unicode.ToUpper(ch))
				break
			}
		}
		if len(initials) == 2 {
			break
		}
	}
	if len(initials) == 0 {
		return "?"
	}
	return string(initials)
}

func readerAvatar(name func() string) {
	ui.Row().Style(s.Width(36), s.Height(36), s.Radius(18), s.Background(s.Palette.Accent.Alpha(.13)),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(func() string { return avatarInitial(name()) }).Style(s.TextColor(s.Palette.Accent), s.FontWeight(s.Bold), s.FontSize(13))
	})
}
func (v *View) listReply(b *Mailbox, r mc.Summary, m *mc.Message) func() {
	if r.Headers.ListPostAddress() == "" || m == nil || v.actions.Respond == nil {
		return nil
	}
	return func() { v.actions.Respond(b.Key(r), m, "回复至邮件列表") }
}

func (v *View) singleMessageHeader(r mc.Summary) {
	expanded := ui.NewSignal(false)
	ui.Row().Label("邮件头").Style(wide, s.Align(s.Center), s.Gap(10)).Children(func() {
		v.headerContent(r, expanded, nil)
	})
	v.messageDetails(r, expanded)
}

// Thread cards reserve the recipient line for the preview while folded.
func (v *View) headerContent(r mc.Summary, expanded, open *ui.Signal[bool]) {
	readerAvatar(func() string { return sender(r.From) })
	ui.Column().Style(grow, s.Gap(4)).Children(func() {
		ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
			name, address := mc.AddressParts(r.From)
			if name == "" {
				name = "未知发件人"
			}
			ui.RichText(func() {
				ui.Text(name).Style(s.FontWeight(s.Bold), v.font(16))
				if address != "" {
					ui.Text(" <" + address + ">").Style(v.muted())
				}
			}).Label("发件人信息").Style(grow, v.font(16), s.MaxLines(1)).
				Tooltip(mc.AddressDisplay(r.From, true)).Selectable()
			ui.Text(r.Date.Local().Format("2006-01-02 15:04")).Label("发送时间").Style(v.muted(), s.NoShrink(true))
		})
		if open == nil {
			v.recipientRow(r, expanded)
			return
		}
		ui.Show(open.Get, func() { v.recipientRow(r, expanded) }, func() {
			preview := r.Preview
			if preview == "" {
				preview = title(r.Subject)
			}
			ui.Text(preview).Style(v.muted(), line, s.Height(24))
		})
	})
}

// A stable recipient row; expanding the details never replaces its contents.
func (v *View) recipientRow(r mc.Summary, expanded *ui.Signal[bool]) {
	ui.Row().Style(wide, s.Align(s.Center), s.Gap(8)).Children(func() {
		label, value := "收件人", mc.AddressDisplay(r.To, true)
		if value == "" && r.Cc != "" {
			label, value = "抄送", mc.AddressDisplay(r.Cc, true)
		}
		if value == "" {
			value = "—"
		}
		ui.Text(label+"  "+value).Style(v.muted(), grow, s.MaxLines(1)).Tooltip(value).Selectable()
		ui.Button(func() string {
			if expanded.Get() {
				return "收起"
			}
			return "详情"
		}).
			Style(flat, v.muted(), s.Width(48), s.Height(24), s.PaddingX(0), s.PaddingY(0), s.Justify(s.End), s.Hover(s.Background(s.Transparent), s.TextColor(s.Palette.Accent)), s.Pressed(s.Background(s.Transparent), s.TextColor(s.Palette.AccentPressed))).
			OnClick(func() { expanded.Set(!expanded.Peek()) })
	})
}

type detailField struct{ label, value string }

func headerFields(r mc.Summary) []detailField {
	h := r.Headers
	replyTo := r.ReplyTo
	if replyTo == r.From {
		replyTo = ""
	}
	fields := []detailField{}
	for _, field := range []detailField{
		{"发件人", r.From}, {"收件人", r.To}, {"抄送", r.Cc}, {"代发人", h.Sender}, {"回复地址", replyTo},
		{"重新投递发件人", h.ResentFrom}, {"重新投递发送者", h.ResentSender}, {"重新投递收件人", h.ResentTo},
	} {
		if field.value != "" {
			fields = append(fields, detailField{field.label, mc.AddressDisplay(field.value, true)})
		}
	}
	for _, field := range []detailField{
		{"邮件列表", h.ListID}, {"列表发帖地址", h.ListPostAddress()}, {"列表帮助", h.ListHelp}, {"列表归档", h.ListArchive},
		{"自动提交", h.AutoSubmitted}, {"Message-ID", r.MessageID}, {"In-Reply-To", r.Parent}, {"References", r.Thread.References},
	} {
		if field.value != "" {
			fields = append(fields, field)
		}
	}
	if h.ListUnsubscribe != "" {
		fields = append(fields, detailField{"列表退订", "支持退订（尚未提供退订操作）"})
	}
	return fields
}

func (v *View) messageDetails(r mc.Summary, expanded *ui.Signal[bool]) {
	fields := headerFields(r)
	ui.Show(expanded.Get, func() {
		ui.Column().Label("邮件详情").Style(wide, s.Background(s.Palette.Surface), s.Radius(8), s.Padding(12), s.Gap(6)).Children(func() {
			ui.Text("邮件详情").Style(v.muted(), s.FontWeight(s.Bold))
			for _, field := range fields {
				ui.Row().Style(wide, s.Align(s.Start), s.Gap(10)).Children(func() {
					ui.Text(field.label).Style(v.muted(), s.Width(112), s.NoShrink(true))
					ui.Text(field.value).Style(grow, v.font(13)).Selectable()
				})
			}
			if len(fields) == 0 {
				ui.Text("没有其他邮件头信息").Style(v.muted())
			}
		})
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

func (v *View) managementToolbar(b *Mailbox, r mc.Summary) {
	k := b.Key(r)
	ui.Row().Label("邮件管理工具栏").Disabled(v.state.Locked).Style(wide, s.Align(s.Center), s.Gap(2), s.Wrap(true)).Children(func() {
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
		ui.MenuButton("移动到", func(menu *ui.Menu) { v.moveMenu(menu, b, k) }).Style(flat).Disabled(!canMove(b))
		ui.Button(markLabel(r.Seen)).Style(flat).OnClick(func() {
			if v.actions.SetSeen != nil {
				v.actions.SetSeen(k, !r.Seen)
			}
		})
		if v.actions.CopyMIME != nil {
			ui.Button("复制原始 MIME").Style(flat).Tooltip("包含完整邮件头、正文和附件，分享前请检查敏感信息").OnClick(func() { v.actions.CopyMIME(k) })
		}
	})
}

func (v *View) messageMenu(b *Mailbox, r mc.Summary) {
	ui.Button("⋯").Label("邮件操作 "+title(r.Subject)).Tooltip("邮件操作").Style(flat, s.Width(32), s.Height(32), s.PaddingX(4), v.font(20), s.Hover(), s.Pressed()).Disabled(v.state.Locked).Menu(func(menu *ui.Menu) {
		v.messageMenuItems(menu, b, r)
	})
}

func (v *View) messageMenuItems(menu *ui.Menu, b *Mailbox, r mc.Summary) {
	k := b.Key(r)
	menu.Item("归档邮件").OnClick(func() {
		if v.actions.Move != nil {
			v.actions.Move(k, "", "archive")
		}
	})
	menu.Item("移至废纸篓").OnClick(func() {
		if v.actions.Move != nil {
			v.actions.Move(k, "", "trash")
		}
	})
	menu.Item(markLabel(r.Seen)).OnClick(func() {
		if v.actions.SetSeen != nil {
			v.actions.SetSeen(k, !r.Seen)
		}
	})
	menu.Submenu("移动到", func(sub *ui.Menu) { v.moveMenu(sub, b, k) }).Disabled(!canMove(b))
	if v.actions.CopyMIME != nil {
		menu.Separator()
		menu.Item("复制原始 MIME").OnClick(func() { v.actions.CopyMIME(k) })
	}
}

func (v *View) responseActions(size ui.Reader[ui.Size], b *Mailbox, r mc.Summary, m *mc.Message) {
	if m == nil {
		return
	}
	act := func(action string) {
		if v.actions.Respond != nil {
			v.actions.Respond(b.Key(r), m, action)
		}
	}
	ui.Row().Disabled(v.state.Locked).Style(wide, s.Align(s.Center), s.Gap(6), s.Wrap(true), s.PaddingY(6)).Children(func() {
		ui.Button("").Label("回复").Style(flat, s.Background(s.Palette.Accent.Alpha(.10))).OnClick(func() { act("回复") }).Children(func() {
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
				}).Style(flat)
				return
			}
			for _, action := range actions {
				ui.Button(action).Style(flat).OnClick(func() { act(action) })
			}
		})
		if listReply := v.listReply(b, r, m); listReply != nil {
			ui.Button("回复至邮件列表").Style(flat).OnClick(listReply)
		}
	})
}
