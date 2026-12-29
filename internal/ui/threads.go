package ui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

type messageReference struct {
	id       string
	validity uint32
}

// threads groups loaded messages by standard reply headers. Replies
// to the same missing parent still belong together. Ambiguous duplicate IDs
// are not used as parents. Both groups and their members keep mailbox order.
func (b Mailbox) threads() [][]Row {
	ids := make(map[messageReference]int)
	roots := make([]int, len(b.Items))
	for i, item := range b.Items {
		roots[i] = i
		if item.RemoteThread != "" || item.MessageID == "" {
			continue
		}
		ref := messageReference{item.MessageID, item.Validity}
		if _, exists := ids[ref]; exists {
			ids[ref] = -1
		} else {
			ids[ref] = i + 1
		}
	}
	root := func(i int) int {
		for i != roots[i] {
			roots[i] = roots[roots[i]]
			i = roots[i]
		}
		return i
	}
	join := func(a, b int) {
		left, right := root(a), root(b)
		roots[max(left, right)] = min(left, right)
	}
	native := make(map[string]int)
	missing := make(map[messageReference]int)
	for i, item := range b.Items {
		if item.RemoteThread != "" {
			if parent, ok := native[item.RemoteThread]; ok {
				join(i, parent)
			} else {
				native[item.RemoteThread] = i
			}
			continue
		}
		refs := strings.Fields(item.Thread.References)
		// RFC 5256 uses the first In-Reply-To ID only if References is absent.
		if len(refs) == 0 && item.Parent != "" {
			refs = append(refs, item.Parent)
		}
		for _, id := range refs {
			if id == item.MessageID {
				continue
			}
			ref := messageReference{id, item.Validity}
			parent, found := ids[ref]
			if parent < 0 {
				continue
			}
			if !found {
				parent = missing[ref]
				if parent == 0 {
					missing[ref] = i + 1
					continue
				}
			}
			join(i, parent-1)
		}
	}
	groups := make([][]Row, 0, len(b.Items))
	positions := make([]int, len(b.Items))
	for i, item := range b.Items {
		r := root(i)
		if r == i {
			positions[i] = len(groups)
			groups = append(groups, nil)
		}
		pos := positions[r]
		groups[pos] = append(groups[pos], Row{Summary: item, Key: b.Key(item)})
	}
	for _, group := range groups {
		if len(group) == 1 {
			continue
		}
		top := &group[0]
		top.Members = make([]Key, len(group))
		seenSenders := make(map[string]bool)
		var people []string
		for i, row := range group {
			top.Members[i] = row.Key
			name := sender(row.From)
			if name != "" && !seenSenders[name] {
				seenSenders[name] = true
				people = append(people, name)
			}
			if !row.Seen {
				top.Unread++
			}
		}
		top.Participants = strings.Join(people, "、")
	}
	return groups
}

func (v *View) threadGroups() *ui.Memo[[][]Row] {
	return ui.NewMemoFunc(func() [][]Row {
		return v.state.Box.Get().threads()
	}, nil)
}

func threadFor(groups [][]Row, key Key) []Row {
	for _, group := range groups {
		if slices.Contains(group[0].Members, key) {
			return group
		}
	}
	return nil
}

// The mailbox and the thread summary keep their inbox order. Only the
// individual messages are presented in chronological order.
func chronological(group []Row) []Row {
	rows := slices.Clone(group)
	slices.SortFunc(rows, func(a, b Row) int {
		if n := a.Date.Compare(b.Date); n != 0 {
			return n
		}
		return cmp.Compare(a.Key.UID, b.Key.UID)
	})
	return rows
}

// The smallest UID stays stable when new replies arrive.
func threadKey(group []Row) Key {
	key := group[0].Key
	for _, r := range group[1:] {
		if r.Key.UID < key.UID {
			key = r.Key
		}
	}
	return key
}

func (v *View) threadTarget(group []Row) Key {
	rows := chronological(group)
	for _, r := range rows {
		if !r.Seen {
			return r.Key
		}
	}
	if last, ok := v.threadResume[threadKey(group)]; ok && slices.Contains(group[0].Members, last) {
		return last
	}
	return rows[len(rows)-1].Key
}

func threadRows(groups [][]Row, isExpanded func(Key) bool) []Row {
	rows := make([]Row, 0, len(groups))
	for _, group := range groups {
		head := group[0]
		head.Expanded = slices.ContainsFunc(head.Members, isExpanded)
		rows = append(rows, head)
		if head.Expanded {
			for i, member := range chronological(group) {
				rows = append(rows, Row{Summary: member.Summary, Key: member.Key, Child: true, LastChild: i == len(group)-1})
			}
		}
	}
	return rows
}
