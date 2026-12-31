package ui

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
)

// Use the server's actual folder ID, including providers whose Drafts folder
// is nested. Local drafts never enter remote selection, sync or move commands.
func draftFolder(fs []mail.Folder) string {
	for _, f := range fs {
		if f.Selectable && f.DisplayRole() == mail.RoleDrafts {
			return f.Name
		}
	}
	return ""
}

func accountDrafts(all []LocalDraft, accountID string) []LocalDraft {
	var entries []LocalDraft
	for _, d := range all {
		if accountID != "" && d.AccountID == accountID {
			entries = append(entries, d)
		}
	}
	return entries
}

func (d LocalDraft) detail() string {
	text := d.Mode
	if d.Source.Sent != "" {
		text += " · " + d.Source.Sent
	}
	if d.To != "" {
		text += " · " + d.To
	}
	return text
}

func (v *View) draftMenu(menu *ui.Menu, entries []LocalDraft) {
	for _, d := range entries {
		menu.Item(title(d.Subject) + " · " + d.detail()).OnClick(func() { v.actions.OpenLocalDraft(d.ID) })
	}
}

// Until the provider advertises a Drafts folder, offer the local entries in
// the account tree without inventing a folder ID that might reach the server.
func (v *View) accountDraftButton(accountID string) {
	st := v.state
	entries := ui.NewMemoFunc(func() []LocalDraft {
		return accountDrafts(st.LocalDrafts.Get(), accountID)
	}, slices.Equal[[]LocalDraft])
	ui.Show(func() bool { return len(entries.Get()) > 0 }, func() {
		ui.ButtonBase().Label("草稿箱").Tooltip("草稿箱 · 仅保存在本机").Disabled(st.Locked).
			Style(sidebarNav, wide, s.PaddingLeft(18)).
			Menu(func(m *ui.Menu) { v.draftMenu(m, entries.Peek()) }).Children(func() {
			ui.Icon(folderIcons["草稿箱"]).Style(s.FontSize(16))
			ui.Text("草稿箱").Style(grow, s.MaxLines(1))
			ui.Text(func() string { return fmt.Sprint(len(entries.Get())) }).Style(v.muted())
		})
	})
}

func (v *View) draftSection() func() bool {
	st := v.state
	entries := ui.NewMemoFunc(func() []LocalDraft {
		b := st.Box.Get()
		if v.actions.OpenLocalDraft == nil || st.Search.Get() != nil || b.Folder == "" || draftFolder(b.Folders) != b.Folder {
			return nil
		}
		return accountDrafts(st.LocalDrafts.Get(), b.Account.ID)
	}, slices.Equal[[]LocalDraft])
	visible := func() bool { return len(entries.Get()) > 0 }
	ui.Show(visible, func() {
		ui.Text(func() string { return fmt.Sprintf("仅在本机 · %d 份草稿", len(entries.Get())) }).Style(v.muted(), s.Padding(4, 8))
		ui.List(entries.Get, func(d LocalDraft) string { return d.ID }, func(d LocalDraft, item ui.ListRow) {
			ui.ButtonBase().Label("继续编辑 "+title(d.Subject)).Tooltip(title(d.Subject)+"\n"+d.detail()).
				Style(flat, wide, s.Padding(6, 8), s.Gap(8), s.Justify(s.Start), s.Hover(s.Background(mailHover))).
				OnClick(func() { v.actions.OpenLocalDraft(d.ID) }).Children(func() {
				ui.Icon(folderIcons["草稿箱"]).Style(s.FontSize(16), s.TextColor(mailAccent))
				ui.Column().Style(grow, s.Gap(3)).Children(func() {
					ui.Text(title(d.Subject)).Style(line, v.font(14), s.FontWeight(s.Medium))
					ui.Text(d.detail()).Style(line, v.muted())
				})
			})
		}).Label("本机未发送邮件").EstimatedRowHeight(56).Style(wide, s.Height(func() float32 { return float32(min(3, len(entries.Get()))) * 56 * TextSizeScale(st.TextSize.Get()) }), s.PaddingRight(mailScrollbarGutter))
		ui.Divider().Style(wide, s.Background(mailLine))
		ui.Show(func() bool { return len(st.Box.Get().Items) > 0 }, func() {
			ui.Text("服务器草稿").Style(v.muted(), s.Padding(4, 8))
		})
	})
	return visible
}
