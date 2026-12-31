package ui

import (
	"slices"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// Key identifies a message by account scope, folder, UIDVALIDITY and UID.
type Key struct {
	Box, Folder   string
	Validity, UID uint32
}

// Row is a rendered mail, optionally representing a thread.
type Row struct {
	mail.Summary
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
	Account account.Account
	Folder  string
	Folders []mail.Folder
	Items   []mail.Summary
	More    bool
}

func (b Mailbox) Key(s mail.Summary) Key {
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

// Count unread messages in every affected view, including other Gmail
// labels on the same message. Parent folders do not aggregate children.
func (b *Mailbox) AdjustUnread(before, after mail.Summary, dest string) bool {
	membership := func(s mail.Summary, folder string) []string {
		if s.Seen {
			return nil
		}
		if s.IMAP != nil {
			return s.IMAP.Views
		}
		if b.Account.Protocol() == account.Gmail {
			return s.GmailFolders()
		}
		return []string{folder}
	}
	old, current := membership(before, b.Folder), membership(after, dest)
	changed := false
	for i, f := range b.Folders {
		if !f.CountKnown {
			continue
		}
		was, now := slices.Contains(old, f.Name), slices.Contains(current, f.Name)
		if was == now {
			continue
		}
		if !changed {
			b.Folders = slices.Clone(b.Folders)
			changed = true
		}
		if now {
			b.Folders[i].Unseen++
		} else if f.Unseen > 0 {
			b.Folders[i].Unseen--
		}
	}
	return changed
}

// SearchView is the list shown while a query is active. Mailbox.Items stays
// untouched, so clearing the query restores the loaded page, selection and
// reader without reloading anything.
type SearchView struct {
	Snippets  map[mail.LocalID]string
	Remote    bool
	Query     string
	Loading   bool
	Items     []mail.Summary
	Total     int
	Cached    int
	Truncated bool
	Fallback  bool
	Loaded    int
	Problem   string
}

func (sv *SearchView) Clone() *SearchView {
	cp := *sv
	cp.Items = append([]mail.Summary(nil), sv.Items...)
	return &cp
}

// SearchRows converts search hits into untitled top-level list rows.
func SearchRows(b *Mailbox, sv *SearchView) []Row {
	out := make([]Row, 0, len(sv.Items))
	for _, s := range sv.Items {
		if snippet := sv.Snippets[s.UID]; snippet != "" {
			s.Preview = snippet
		}
		out = append(out, Row{Summary: s, Key: b.Key(s)})
	}
	return out
}

// ResolveSelection is the reactive form of locating a selected message in the
// loaded page, current search results, pinned summary or open message.
func ResolveSelection(b *Mailbox, sv *SearchView, picked *mail.Summary, m *mail.Message, k Key) (mail.Summary, bool) {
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
	return mail.Summary{}, false
}
