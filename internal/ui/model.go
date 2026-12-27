package ui

import (
	"slices"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

// Key identifies a message by account scope, folder, UIDVALIDITY and UID.
type Key struct {
	Box, Folder   string
	Validity, UID uint32
}

// Row is a rendered mailbox row with its thread depth.
type Row struct {
	mc.Summary
	Key   Key
	Depth int
}

// Mailbox is the immutable view snapshot of one open folder.
type Mailbox struct {
	Account mc.Account
	Folder  string
	Folders []mc.Folder
	Items   []mc.Summary
	More    bool
}

func (b Mailbox) Key(s mc.Summary) Key {
	return Key{b.Account.ID, b.Folder, s.Validity, uint32(s.UID)}
}

func (b Mailbox) Find(k Key) int {
	for j, s := range b.Items {
		if b.Key(s) == k {
			return j
		}
	}
	return -1
}

// Rows puts replies directly below their parent, keeping newest conversations
// first. Message IDs are untrusted and may be duplicated or cyclic.
func (b Mailbox) Rows() []Row {
	ids := map[string]int{}
	for j, s := range b.Items {
		if s.MessageID != "" {
			ids[s.MessageID] = j
		}
	}
	children := map[int][]int{}
	parents := map[int]int{}
	for j, s := range b.Items {
		if p, ok := ids[s.Parent]; ok && p != j {
			parents[j] = p
			children[p] = append(children[p], j)
		}
	}
	done := map[int]bool{}
	out := []Row{}
	var visit func(int, int)
	visit = func(j, d int) {
		if done[j] {
			return
		}
		done[j] = true
		s := b.Items[j]
		out = append(out, Row{s, b.Key(s), d})
		for _, n := range children[j] {
			visit(n, min(4, d+1))
		}
	}
	for j := range b.Items {
		if done[j] {
			continue
		}
		p := j
		for n := 0; n < len(b.Items); n++ {
			v, ok := parents[p]
			if !ok {
				break
			}
			p = v
		}
		visit(p, 0)
	}
	return out
}

func (b *Mailbox) AdjustUnread(folder string, delta int) {
	for i, f := range b.Folders {
		if f.Name != folder || !f.CountKnown {
			continue
		}
		b.Folders = slices.Clone(b.Folders)
		b.Folders[i].Unseen = uint32(max(0, int(f.Unseen)+delta))
		return
	}
}

// SearchView is the list shown while a query is active. Mailbox.Items stays
// untouched, so clearing the query restores the loaded page, selection and
// reader without reloading anything.
type SearchView struct {
	Query     string
	Loading   bool
	Items     []mc.Summary
	Total     int
	Cached    int
	Truncated bool
	Fallback  bool
	Loaded    int
	Problem   string
}

func (sv *SearchView) Clone() *SearchView {
	cp := *sv
	cp.Items = append([]mc.Summary(nil), sv.Items...)
	return &cp
}

// SearchRows converts search hits into untitled top-level list rows.
func SearchRows(b *Mailbox, sv *SearchView) []Row {
	out := make([]Row, 0, len(sv.Items))
	for _, s := range sv.Items {
		out = append(out, Row{Summary: s, Key: b.Key(s)})
	}
	return out
}

// ResolveSelection is the reactive form of locating a selected message in the
// loaded page, current search results, pinned summary or open message.
func ResolveSelection(b *Mailbox, sv *SearchView, picked *mc.Summary, m *mc.Message, k Key) (mc.Summary, bool) {
	if j := b.Find(k); j >= 0 {
		return b.Items[j], true
	}
	if sv != nil {
		for _, s := range sv.Items {
			if b.Key(s) == k {
				return s, true
			}
		}
	}
	if picked != nil && b.Key(*picked) == k {
		return *picked, true
	}
	if m != nil && b.Key(m.Summary) == k {
		return m.Summary, true
	}
	return mc.Summary{}, false
}
