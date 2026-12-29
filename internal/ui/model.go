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

// Row is a rendered mail, optionally representing a thread.
type Row struct {
	mc.Summary
	Key          Key
	Members      []Key
	Unread       int
	Participants string
	Expanded     bool
	Child        bool
	LastChild    bool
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
	Remote    bool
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
