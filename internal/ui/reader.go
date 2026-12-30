package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

func (v *View) welcome() {
	ui.Column().Style(wide, grow, s.Align(s.Center), s.Justify(s.Center), s.Gap(14)).Children(func() {
		ui.Icon(folderIcons["收件箱"]).Style(v.font(56), s.TextColor(s.Palette.Accent))
		ui.Text("欢迎使用 Mailvell").Style(v.heading())
		ui.Text("添加邮箱，开始收发邮件。支持 Microsoft Graph、Gmail API、IMAP 和 SMTP。").Style(v.muted())
		ui.Show(v.state.SuggestRecovery.Get, func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Button("发现已保存的邮箱，选择添加").Disabled(v.state.Locked).OnClick(v.actions.DiscoverAccounts)
				ui.Button("跳过").OnClick(func() { v.state.SuggestRecovery.Set(false) })
			})
		})
		ui.PrimaryButton("添加邮箱").Style(s.MarginTop(10), s.PaddingX(32), s.Height(38)).Disabled(v.state.Locked).OnClick(func() {
			if v.actions.AddAccount != nil {
				v.actions.AddAccount()
			}
		})
		if !v.actions.PlainStorage && v.actions.DiscoverAccounts != nil {
			ui.Show(func() bool { return !v.state.SuggestRecovery.Get() }, func() {
				ui.Button("从已保存的邮箱添加").Style(flat).Disabled(v.state.Locked).OnClick(v.actions.DiscoverAccounts)
			})
		}

	})
	ui.Row().Style(wide, s.Padding(12)).Children(func() {
		ui.Button("设置").Style(flat).OnClick(v.openSettings)
	})
}

func (v *View) emptyReader() {
	ui.Column().Style(wide, grow, s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
		ui.Icon(markUnreadIcon).Style(v.muted(), v.font(44))
		ui.Text(func() string {
			if v.state.Restoring.Get() {
				return "正在恢复上次阅读…"
			}
			return "选择一封邮件阅读"
		}).Style(v.heading())
		ui.Text(ui.ShortcutText(ui.Cmd, ui.KeyN) + "  写邮件     " + ui.ShortcutText(ui.Cmd, ui.KeyR) + "  刷新").Style(v.muted())
	})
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

type detailField struct{ label, value string }

func headerFields(r mail.Summary) []detailField {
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
			fields = append(fields, detailField{field.label, codec.AddressDisplay(field.value, true)})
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

func markLabel(seen bool) string {
	if seen {
		return "标为未读"
	}
	return "标为已读"
}

func (v *View) labelMenu(menu *ui.Menu, b *Mailbox, r mail.Summary) {
	if v.actions.SetLabel == nil || !slices.ContainsFunc(b.Folders, func(f mail.Folder) bool { return f.Label }) {
		return
	}
	k := b.Key(r)
	menu.Submenu("标签", func(sub *ui.Menu) {
		labels := FolderLabels(b.Folders)
		for _, f := range b.Folders {
			if !f.Label {
				continue
			}
			add := !r.HasLabel(f.Name)
			text := "添加 · "
			if !add {
				text = "移除 · "
			}
			sub.Item(text + labels[f.Name]).OnClick(func() { v.actions.SetLabel(k, f.Name, add) })
		}
	})
}

func canMove(b *Mailbox) bool {
	return slices.ContainsFunc(b.Folders, func(f mail.Folder) bool {
		return f.Selectable && f.Name != b.Folder && !f.NoMove
	})
}

func (v *View) moveMenu(menu *ui.Menu, b *Mailbox, k Key) {
	folders := b.Folders
	labels := FolderLabels(folders)
	for _, f := range folders {
		if f.Selectable && f.Name != b.Folder && !f.NoMove {
			menu.Item(labels[f.Name]).OnClick(func() {
				if v.actions.Move != nil {
					v.actions.Move(k, f.Name, "")
				}
			})
		}
	}
}
