package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
)

// FolderOrder is a local preference for one sibling group. Published slices
// are immutable because the session writer may still be serializing them.
type FolderOrder struct {
	Parent FolderBranch
	IDs    []string
}

type folderDrag struct {
	Parent FolderBranch
	ID     string
}

func orderedSiblings(fs []mail.Folder, ids []string) []mail.Folder {
	if len(ids) == 0 {
		return fs
	}
	remaining := make(map[string]mail.Folder, len(fs))
	for _, f := range fs {
		remaining[f.Name] = f
	}
	out := make([]mail.Folder, 0, len(fs))
	for _, id := range ids {
		if f, ok := remaining[id]; ok {
			out = append(out, f)
			delete(remaining, id)
		}
	}
	// New folders follow the user's ordered folders in their default order.
	for _, f := range fs {
		if _, ok := remaining[f.Name]; ok {
			out = append(out, f)
		}
	}
	return out
}

func (st *State) setFolderOrder(parent FolderBranch, ids []string) {
	orders := slices.Clone(st.FolderOrders.Peek())
	orders = slices.DeleteFunc(orders, func(o FolderOrder) bool { return o.Parent == parent })
	if len(ids) > 0 {
		orders = append(orders, FolderOrder{Parent: parent, IDs: ids})
	}
	st.FolderOrders.Set(orders)
}

func (v *View) folderReorder(el ui.Element, parent FolderBranch, rows []mail.Folder, index int, custom bool) {
	target := rows[index].Name
	move := func(source string, after bool) {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.Name
		}
		from := slices.Index(ids, source)
		if from < 0 || from == index {
			return
		}
		to := index
		if after {
			to++
		}
		if from < to {
			to--
		}
		if from == to {
			return
		}
		ids = slices.Delete(ids, from, from+1)
		ids = slices.Insert(ids, to, source)
		v.state.setFolderOrder(parent, ids)
	}
	marker := ui.NewSignal(0)
	position := func(src folderDrag, at ui.Point) int {
		if src.Parent != parent || src.ID == target || v.state.Locked.Peek() {
			return 0
		}
		if at.Y < el.Bounds().Center().Y {
			return -1
		}
		return 1
	}
	el.Drag(folderDrag{Parent: parent, ID: target}).
		OnDragMove(func(src folderDrag, at ui.Point) { marker.Set(position(src, at)) }).
		OnDragOver(func(_ folderDrag, over bool) {
			if !over {
				marker.Set(0)
			}
		}).
		OnDrop(func(src folderDrag, at ui.Point) {
			if pos := position(src, at); pos != 0 {
				move(src.ID, pos > 0)
			}
		}).
		Style(s.When(func() bool { return marker.Get() < 0 }, s.BorderWidth(2, 0, 0, 0), s.BorderColor(s.Palette.Accent)),
			s.When(func() bool { return marker.Get() > 0 }, s.BorderWidth(0, 0, 2, 0), s.BorderColor(s.Palette.Accent))).
		ContextMenu(func(menu *ui.Menu) {
			menu.Item("上移").Disabled(index == 0).OnClick(func() {
				if index > 0 {
					move(rows[index-1].Name, true)
				}
			})
			menu.Item("下移").Disabled(index+1 == len(rows)).OnClick(func() {
				if index+1 < len(rows) {
					move(rows[index+1].Name, false)
				}
			})
			menu.Item("恢复同级默认顺序").Disabled(!custom).OnClick(func() { v.state.setFolderOrder(parent, nil) })
		})
}
