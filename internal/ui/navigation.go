package ui

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/storage"
)

var (
	composeIcon = glyph("M12 4 H5 Q3 4 3 6 V19 Q3 21 5 21 H18 Q20 21 20 19 V12 M9 15 L10 11 18 3 Q21 1 22 5 L13 14 Z")
	pinIcon     = glyph("M8 3 H16 M9 3 V9 L5 14 V15 H19 V14 L15 9 V3 M12 15 V22")
	refreshIcon = glyph("M21 5 V11 H15 M3 19 V13 H9 M4 9 A8.5 8.5 0 0 1 20 9 L21 11 M3 13 L4 15 A8.5 8.5 0 0 0 20 15")
)

func (v *View) writeButton() {
	slim := v.state.SideCollapsed.Get
	ui.ButtonBase().Label("写邮件").Tooltip("写邮件  "+ui.ShortcutText(ui.Cmd, ui.KeyN)).
		Style(wide, s.Height(38), s.Radius(9), s.PaddingX(12), s.Gap(8), s.Justify(s.Start),
			s.When(slim, s.Justify(s.Center), s.PaddingX(0)),
			s.Background(s.LightDark(s.Hex("#282e39"), s.Hex("#dae3f1"))),
			s.TextColor(s.LightDark(s.Hex("#ffffff"), s.Hex("#202329"))),
			s.Hover(s.Background(s.LightDark(s.Hex("#3a4353"), s.Hex("#f1f5ff")))),
			s.Pressed(s.Background(s.LightDark(s.Hex("#171c26"), s.Hex("#b4c2d6"))))).
		Disabled(v.state.Locked).OnClick(func() {
		if v.actions.NewMessage != nil {
			v.actions.NewMessage()
		}
	}).Children(func() {
		ui.Icon(composeIcon).Style(s.FontSize(17))
		ui.Show(func() bool { return !slim() }, func() {
			ui.Text("写邮件").Style(grow, v.font(14), s.FontWeight(s.Bold), s.MaxLines(1))
			ui.Text(ui.ShortcutText(ui.Cmd, ui.KeyN)).Style(s.FontSize(11), s.Opacity(.75))
		})
	})
}

func (v *View) foldersFor(ac account.Account) []mail.Folder {
	var fs []mail.Folder
	if b := v.state.Box.Get(); b.Account.ID == ac.ID {
		fs = b.Folders
	} else if v.actions.Folders != nil {
		_ = v.state.DirectoryRevision.Get()
		fs = v.actions.Folders(ac.ID)
	}
	if len(fs) == 0 {
		return []mail.Folder{{Name: "INBOX", Selectable: true}}
	}
	return fs
}

// Menus use the same remote IDs, hierarchy and local sibling order as the tree.
// A readable parent gets its own entry before the submenu's children.
func (v *View) folderMenu(menu *ui.Menu, ac account.Account) {
	fs := v.foldersFor(ac)
	children := map[string][]mail.Folder{}
	for _, f := range fs {
		children[f.ParentID] = append(children[f.ParentID], f)
	}
	labels := siblingLabels(fs)
	scope := storage.Scope(ac)
	orders := map[string][]string{}
	for _, o := range v.state.FolderOrders.Peek() {
		if o.Parent.Scope == scope {
			orders[o.Parent.ID] = o.IDs
		}
	}
	var add func(*ui.Menu, string)
	add = func(m *ui.Menu, parent string) {
		for _, f := range orderedSiblings(children[parent], orders[parent]) {
			name := labels[f.Name]
			if f.CountKnown && f.Unseen > 0 {
				name += fmt.Sprintf("  (%d)", f.Unseen)
			}
			open := func() {
				if !v.state.Locked.Peek() && v.actions.OpenFolder != nil {
					v.actions.OpenFolder(ac, f.Name)
				}
			}
			if len(children[f.Name]) > 0 {
				m.Submenu(name, func(sub *ui.Menu) {
					if f.Selectable {
						sub.Item("打开 " + labels[f.Name]).OnClick(open)
						sub.Separator()
					}
					add(sub, f.Name)
				})
			} else if f.Selectable {
				m.Item(name).OnClick(open)
			}
		}
	}
	add(menu, "")
	if draftFolder(fs) == "" && v.actions.OpenLocalDraft != nil {
		if entries := accountDrafts(v.state.LocalDrafts.Peek(), ac.ID); len(entries) > 0 {
			menu.Submenu("草稿箱", func(sub *ui.Menu) { v.draftMenu(sub, entries) })
		}
	}
}

func (v *View) pinnedFolders() {
	st := v.state
	ui.Show(func() bool { return len(st.Pinned.Get()) > 0 }, func() {
		ui.Text("常用").Style(v.muted(), v.font(12), s.PaddingLeft(8)).Hidden(st.SideCollapsed)
		ui.ScrollView().Label("常用文件夹").Style(wide, s.MinHeight(30), s.MaxHeight(154)).Children(func() {
			ui.DynamicOnFunc(st.Pinned.Get, func(pins []FolderBranch) {
				for _, pin := range pins {
					ui.DynamicOn(func() account.Account {
						for _, ac := range st.Config.Get().Accounts {
							if storage.Scope(ac) == pin.Scope {
								return ac
							}
						}
						return account.Account{}
					}, func(ac account.Account) {
						if ac.ID == "" {
							return
						}
						folder := ui.NewMemo(func() mail.Folder {
							for _, f := range v.foldersFor(ac) {
								if f.Name == pin.ID {
									return f
								}
							}
							return mail.Folder{}
						})
						name := func() string {
							f := folder.Get()
							if f.Name == "" {
								return pin.ID
							}
							return FolderName(f)
						}
						label := func() string { return name() + " · " + accountName(ac) }
						active := func() bool { b := st.Box.Get(); return b.Account.ID == ac.ID && b.Folder == pin.ID }
						ui.ButtonBase().Label(label).Tooltip(func() string { return label() + "\n" + ac.Email + " · " + pin.ID }).
							Style(sidebarNav, s.When(active, s.Background(mailChosen)), s.When(st.SideCollapsed.Get, s.Justify(s.Center))).
							OnClick(func() {
								if !st.Locked.Peek() && folder.Peek().Selectable && v.actions.OpenFolder != nil {
									v.actions.OpenFolder(ac, pin.ID)
								}
							}).
							ContextMenu(func(menu *ui.Menu) { menu.Item("从常用移除").OnClick(func() { st.togglePin(pin) }) }).
							Children(func() {
								ui.Icon(func() *ui.SVG {
									if icon := folderIcons[name()]; icon != nil {
										return icon
									}
									return folderIcon
								}).Style(s.FontSize(16))
								ui.Show(func() bool { return !st.SideCollapsed.Get() }, func() {
									ui.Text(name).Style(grow, s.MaxLines(1))
									ui.Text(accountName(ac)).Style(v.muted(), v.font(12), s.MaxWidth(62), s.MaxLines(1))
								})
							})
					})
				}
			}, slices.Equal[[]FolderBranch])
		})
		ui.Divider().Style(wide, s.Background(mailLine))
	})
}

func (st *State) togglePin(pin FolderBranch) {
	pins := slices.Clone(st.Pinned.Peek())
	if i := slices.Index(pins, pin); i >= 0 {
		pins = slices.Delete(pins, i, i+1)
	} else {
		pins = append(pins, pin)
	}
	st.Pinned.Set(pins)
}

func (v *View) listHeader(sel *mailSelection) {
	st := v.state
	pin := ui.NewMemo(func() FolderBranch {
		b := st.Box.Get()
		return FolderBranch{Scope: storage.Scope(b.Account), ID: b.Folder}
	})
	pinned := func() bool { return slices.Contains(st.Pinned.Get(), pin.Get()) }
	ui.Row().Style(wide, s.Height(60), s.Align(s.Center), s.PaddingLeft(14), s.Gap(2)).Children(func() {
		ui.Column().Style(grow).Children(func() {
			ui.Text(func() string {
				b := st.Box.Get()
				if name := FolderLabels(b.Folders)[b.Folder]; name != "" {
					return name
				}
				return FolderName(mail.Folder{Name: b.Folder})
			}).Style(wide, v.font(19), s.FontWeight(s.Bold), s.MaxLines(1)).TooltipTruncated()
			ui.Show(func() bool { return len(st.Config.Get().Accounts) > 1 }, func() {
				ui.Text(func() string { return accountName(st.Box.Get().Account) }).Style(wide, v.muted(), v.font(12), s.MaxLines(1)).TooltipTruncated()
			})
		})
		if v.actions.MarkMany != nil {
			ui.Show(func() bool { return st.Search.Get() == nil && len(st.Box.Get().Items) > 0 }, func() {
				ui.Button("选择").Style(flat, v.font(12), s.TextColor(mailMuted), s.PaddingX(6)).OnClick(func() { sel.active.Set(true) })
			})
		}
		hint := func() string {
			if pinned() {
				return "从常用移除"
			}
			return "固定到常用"
		}
		ui.Button("").Label(hint).Tooltip(hint).Style(iconButton, s.TextColor(mailMuted), s.When(pinned, s.TextColor(mailAccent), s.Background(mailGroup))).
			Disabled(func() bool { return pin.Get().ID == "" }).OnClick(func() { st.togglePin(pin.Peek()) }).
			Children(func() { ui.Icon(pinIcon).Style(s.FontSize(16)) })
		iconAction(refreshIcon, "刷新当前文件夹").Style(s.TextColor(mailMuted)).Tooltip("刷新当前文件夹  " + ui.ShortcutText(ui.Cmd, ui.KeyR)).OnClick(func() {
			if v.actions.Sync != nil {
				v.actions.Sync(false)
			}
		})
	})
}
