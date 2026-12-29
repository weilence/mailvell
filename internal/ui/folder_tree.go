package ui

import (
	"cmp"
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailcache"
)

type FolderBranch struct{ Scope, ID string }

var roleLabels = map[mail.FolderRole]string{
	mail.RoleInbox: "收件箱", mail.RoleStarred: "已加星标", mail.RoleImportant: "重要邮件",
	mail.RoleSent: "已发送", mail.RoleDrafts: "草稿箱", mail.RoleArchive: "归档",
	mail.RoleAll: "所有邮件", mail.RoleJunk: "垃圾邮件", mail.RoleTrash: "已删除",
}

func FolderName(f mail.Folder) string {
	return cmp.Or(roleLabels[f.DisplayRole()], f.Display, f.Name)
}

// Keep translated siblings distinct. In flat menus show the full path,
// including non-selectable parents, but always dispatch the remote ID.
func siblingLabels(fs []mail.Folder) map[string]string {
	type sibling struct{ parent, label string }
	counts := map[sibling]int{}
	labels := map[string]string{}
	for _, f := range fs {
		name := FolderName(f)
		labels[f.Name] = name
		counts[sibling{f.ParentID, name}]++
	}
	for _, f := range fs {
		if counts[sibling{f.ParentID, labels[f.Name]}] > 1 {
			if f.Label && f.Role == "" && f.Display != "" {
				labels[f.Name] = f.Display + "（自定义标签）"
			} else {
				labels[f.Name] = f.Name
			}
		}
	}
	return labels
}

func FolderLabels(fs []mail.Folder) map[string]string {
	labels := siblingLabels(fs)
	parents := make(map[string]string, len(fs))
	for _, f := range fs {
		parents[f.Name] = f.ParentID
	}
	paths := make(map[string]string, len(fs))
	for _, f := range fs {
		name := labels[f.Name]
		for id, n := f.ParentID, 0; id != "" && n < len(fs); id, n = parents[id], n+1 {
			if labels[id] == "" {
				break
			}
			name = labels[id] + " / " + name
		}
		paths[f.Name] = name
	}
	return paths
}

// Message pages, selection and unread counters change independently of
// the tree. Only changes to the directory structure replace its controls.
func sameFolderTree(a, b []mail.Folder) bool {
	return slices.EqualFunc(a, b, func(x, y mail.Folder) bool {
		x.Unseen, y.Unseen = 0, 0
		x.CountKnown, y.CountKnown = false, false
		return x == y
	})
}

func (v *View) sidebarFolders(ac account.Account, current func() bool) {
	fallback := []mail.Folder{{Name: "INBOX", Selectable: true}}
	folders := ui.NewMemoFunc(func() []mail.Folder {
		var fs []mail.Folder
		if current() {
			fs = v.state.Box.Get().Folders
		} else if v.actions.Folders != nil {
			_ = v.state.DirectoryRevision.Get()
			fs = v.actions.Folders(ac.ID)
		}
		if len(fs) == 0 {
			return fallback
		}
		return fs
	}, slices.Equal[[]mail.Folder])
	selected := ui.NewMemo(func() string {
		if current() {
			return v.state.Box.Get().Folder
		}
		return ""
	})
	ui.DynamicOnFunc(folders.Get, func(fs []mail.Folder) {
		index := make(map[string]int, len(fs))
		for i, f := range fs {
			index[f.Name] = i
		}
		unseen := func(id string) uint32 {
			list := folders.Get()
			i := index[id]
			if i < len(list) && list[i].Name == id && list[i].CountKnown {
				return list[i].Unseen
			}
			return 0
		}
		v.folderTree(ac, fs, selected.Get, unseen)
	}, sameFolderTree)
}

func (v *View) folderTree(ac account.Account, fs []mail.Folder, selected func() string, unseen func(string) uint32) {
	scope := mailcache.Scope(ac)
	children := map[string][]mail.Folder{}
	hasChildren := make(map[string]bool)
	for _, f := range fs {
		hasChildren[f.ParentID] = true
	}
	for _, f := range fs {
		if f.Selectable || hasChildren[f.Name] {
			children[f.ParentID] = append(children[f.ParentID], f)
		}
	}
	labels := siblingLabels(fs)
	branches := v.state.ExpandedFolders
	ui.Dynamic(func() {
		orders := map[string][]string{}
		for _, order := range v.state.FolderOrders.Get() {
			if order.Parent.Scope == scope {
				orders[order.Parent.ID] = order.IDs
			}
		}
		var render func(string, int)
		render = func(parent string, depth int) {
			rows := orderedSiblings(children[parent], orders[parent])
			for index, f := range rows {
				name := labels[f.Name]
				icon := folderIcons[name]
				if icon == nil {
					icon = folderIcon
				}
				branch := FolderBranch{Scope: scope, ID: f.Name}
				hasChildren := len(children[f.Name]) > 0
				toggle := func() { branches.Toggle(branch) }
				disclosure := func() *ui.SVG {
					if branches.Has(branch) {
						return expandedIcon
					}
					return collapsedIcon
				}
				indent := float32(min(depth, 8) * 14)
				ui.Row().Style(wide, s.Align(s.Center), s.PaddingLeft(indent)).Children(func() {
					if hasChildren && f.Selectable {
						ui.ButtonBase().Label(func() string {
							if branches.Has(branch) {
								return "收起 " + name
							}
							return "展开 " + name
						}).Style(flat, s.Width(20), s.Height(28), s.Padding(0)).OnClick(toggle).Children(func() {
							ui.Icon(disclosure).Style(v.muted(), s.FontSize(14))
						})
					}
					tip := name
					if f.Display == "" && f.Role == "" {
						tip = f.Name
					}
					el := ui.ButtonBase().Label(name).Tooltip(tip).Style(sidebarNav, grow, s.Width(0), s.PaddingLeft(18))
					if hasChildren {
						el.Style(s.PaddingLeft(2))
					}
					if f.Selectable {
						el.Disabled(v.state.Locked).OnClick(func() {
							if v.actions.OpenFolder != nil {
								v.actions.OpenFolder(ac, f.Name)
							}
						})
					} else {
						el.OnClick(toggle)
					}
					if len(rows) > 1 || len(orders[parent]) > 0 {
						v.folderReorder(el, FolderBranch{Scope: scope, ID: parent}, rows, index, len(orders[parent]) > 0)
					}
					el.Style(s.When(func() bool { return selected() == f.Name }, selectedNav))
					el.Children(func() {
						if !f.Selectable {
							ui.Icon(disclosure).Style(v.muted(), s.FontSize(14))
						}
						ui.Icon(icon).Style(s.FontSize(16))
						ui.Text(name).Style(grow, s.MaxLines(1))
						ui.Show(func() bool { return unseen(f.Name) > 0 }, func() {
							ui.Text(func() string { return fmt.Sprint(unseen(f.Name)) }).Style(s.NoShrink(true), s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent)).Tooltip(func() string { return fmt.Sprintf("%s · %d 封未读", name, unseen(f.Name)) })
						})
					})
				})
				if hasChildren {
					ui.Show(func() bool { return branches.Has(branch) }, func() { render(f.Name, depth+1) })
				}
			}
		}
		render("", 0)
	})
}
