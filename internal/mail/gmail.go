package mail

import (
	"slices"
	"strings"
)

const GmailAll = "ALL"

func (s Summary) HasLabel(id string) bool { return slices.Contains(strings.Fields(s.Labels), id) }
func (s *Summary) SetLabel(id string, enabled bool) {
	if s.HasLabel(id) == enabled {
		return
	}
	ids := strings.Fields(s.Labels)
	if enabled {
		ids = append(ids, id)
	} else {
		ids = slices.DeleteFunc(ids, func(v string) bool { return v == id })
	}
	s.Labels = strings.Join(ids, " ")
}

// GmailFolders projects the same views as messages.list without includeSpamTrash.
func (s Summary) GmailFolders() []string {
	labels := strings.Fields(s.Labels)
	if slices.Contains(labels, "TRASH") || slices.Contains(labels, "SPAM") {
		return slices.DeleteFunc(labels, func(id string) bool { return id != "TRASH" && id != "SPAM" })
	}
	return append(labels, GmailAll)
}

// GmailMoveLabels is shared by offline projection and remote mutation.
// Trash and untrash use dedicated endpoints on the server.
func GmailMoveLabels(from, to string) (add, remove []string) {
	if to == "TRASH" {
		return []string{"TRASH"}, nil
	}
	if to == GmailAll {
		remove = []string{"INBOX"}
	} else {
		add = []string{to}
	}
	if from == "SPAM" || to != GmailAll && !slices.Contains([]string{GmailAll, "SENT", "DRAFT", "TRASH"}, from) {
		remove = append(remove, from)
	}
	return
}

// ApplyGmailMove updates the local view and reports whether the message
// still belongs in the source list (for example, All Mail).
func (s *Summary) ApplyGmailMove(from, to string) bool {
	add, remove := GmailMoveLabels(from, to)
	if from == "TRASH" {
		s.SetLabel("TRASH", false)
	}
	for _, id := range remove {
		s.SetLabel(id, false)
	}
	for _, id := range add {
		s.SetLabel(id, true)
	}
	return slices.Contains(s.GmailFolders(), from)
}

// GmailViews maps projected labels to their physical IMAP source.
type GmailViews []Folder

func (g GmailViews) Role(name string) FolderRole {
	for _, f := range g {
		if f.Selectable && f.Name == name {
			return f.Role
		}
	}
	return ""
}

func (g GmailViews) Source(folder string) string {
	switch g.Role(folder) {
	case RoleJunk, RoleTrash:
		return folder
	}
	for _, f := range g {
		if f.Selectable && f.Role == RoleAll {
			return f.Name
		}
	}
	return ""
}

// ApplyIMAPMove projects a pending MOVE without changing the physical UID
// used to read the cached message before the next reconciliation.
func (s *Summary) ApplyIMAPMove(folders []Folder, from, to string) bool {
	loc := *s.IMAP
	loc.Views = slices.Clone(loc.Views)
	g := GmailViews(folders)
	if g.Role(to) == RoleJunk || g.Role(to) == RoleTrash {
		loc.Views = []string{to}
	} else {
		remove := from
		if g.Role(to) == RoleAll {
			remove = "INBOX"
		}
		loc.Views = slices.DeleteFunc(loc.Views, func(v string) bool { return v == remove || g.Role(v) == RoleJunk || g.Role(v) == RoleTrash })
		for _, name := range []string{to, g.Source(to)} {
			if name != "" && !slices.Contains(loc.Views, name) {
				loc.Views = append(loc.Views, name)
			}
		}
	}
	s.IMAP = &loc
	return slices.Contains(loc.Views, from)
}
