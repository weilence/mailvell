package mailcore

import (
	"cmp"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
)

// FolderRole describes a mailbox's purpose independently of its localized name.
type FolderRole string

const (
	RoleInbox     FolderRole = "inbox"
	RoleStarred   FolderRole = "starred"
	RoleImportant FolderRole = "important"
	RoleSent      FolderRole = "sent"
	RoleDrafts    FolderRole = "drafts"
	RoleArchive   FolderRole = "archive"
	RoleAll       FolderRole = "all"
	RoleJunk      FolderRole = "junk"
	RoleTrash     FolderRole = "trash"
)

var folderPriority = map[FolderRole]int{
	RoleInbox: 1, RoleStarred: 2, RoleImportant: 3, RoleSent: 4, RoleDrafts: 5, RoleArchive: 6, RoleAll: 7, RoleJunk: 8, RoleTrash: 9,
	"": 10,
}

func orderFolders(fs []Folder) {
	slices.SortStableFunc(fs, func(a, b Folder) int {
		if d := cmp.Compare(folderPriority[a.DisplayRole()], folderPriority[b.DisplayRole()]); d != 0 {
			return d
		}
		return strings.Compare(cmp.Or(a.Display, a.Name), cmp.Or(b.Display, b.Name))
	})
}

func imapRole(name string, attrs []imap.MailboxAttr) FolderRole {
	if strings.EqualFold(name, "INBOX") {
		return RoleInbox
	}
	for _, attr := range attrs {
		switch strings.ToLower(string(attr)) {
		case "\\sent":
			return RoleSent
		case "\\drafts":
			return RoleDrafts
		case "\\trash":
			return RoleTrash
		case "\\archive":
			return RoleArchive
		case "\\junk":
			return RoleJunk
		case "\\flagged":
			return RoleStarred
		case "\\important":
			return RoleImportant
		case "\\all":
			return RoleAll
		}
	}
	return ""
}

// DisplayRole allows conventional root names to supply icons and ordering.
// Never use a guessed role in preference to an explicit SPECIAL-USE target.
func (f Folder) DisplayRole() FolderRole {
	if f.Role != "" || f.ParentID != "" || f.Display != "" {
		return f.Role
	}
	return systemRole(f.Name)
}

func systemRole(name string) FolderRole {
	switch strings.ToLower(name) {
	case "inbox":
		return RoleInbox
	case "starred", "已加星标":
		return RoleStarred
	case "important", "重要", "重要邮件":
		return RoleImportant
	case "all mail", "所有邮件":
		return RoleAll
	case "spam", "junk", "junk email", "垃圾邮件":
		return RoleJunk
	case "trash", "bin", "deleted items", "已删除", "废纸篓", "已删除邮件":
		return RoleTrash
	case "drafts", "草稿", "草稿箱":
		return RoleDrafts
	case "sent", "sent items", "sent mail", "sent messages", "已发送", "已发邮件", "已发送邮件":
		return RoleSent
	case "archive", "archives", "归档":
		return RoleArchive
	}
	return ""
}

func googleRoot(name string) bool {
	return strings.EqualFold(name, "[Gmail]") || strings.EqualFold(name, "[Google Mail]")
}

// IMAPFolders uses the delimiter from each LIST response. A NIL delimiter
// means the complete name is literal, even when it contains '/' or '.'.
func IMAPFolders(host string, data []*imap.ListData) []Folder {
	google := strings.EqualFold(host, "imap.gmail.com") || strings.EqualFold(host, "imap.googlemail.com")
	fs := make([]Folder, 0, len(data))
	seen := make(map[string]bool, len(data))
	for _, d := range data {
		if d.Mailbox != "" {
			seen[d.Mailbox] = true
		}
	}
	for _, d := range data {
		if d.Mailbox == "" || google && googleRoot(d.Mailbox) {
			continue
		}
		f := Folder{Name: d.Mailbox, Selectable: true, Role: imapRole(d.Mailbox, d.Attrs)}
		if d.Status != nil && d.Status.NumUnseen != nil {
			f.CountKnown = true
			f.Unseen = *d.Status.NumUnseen
		}
		for _, attr := range d.Attrs {
			if strings.EqualFold(string(attr), "\\Noselect") || strings.EqualFold(string(attr), "\\NonExistent") {
				f.Selectable = false
			}
		}
		var sep string
		if d.Delim != 0 {
			sep = string(d.Delim)
		}
		// LIST can omit an intermediate parent. Synthesize only containers,
		// never a selectable path or an extra target for a mail operation.
		for {
			path := f.Name
			if sep != "" {
				if i := strings.LastIndex(path, sep); i > 0 && i+len(sep) < len(path) {
					f.ParentID = path[:i]
					f.Display = path[i+len(sep):]
					if google && googleRoot(f.ParentID) {
						f.ParentID = ""
					}
				}
			}
			if google && f.ParentID == "" && f.Role == "" && f.Display != "" {
				f.Role = systemRole(f.Display)
			}
			fs = append(fs, f)
			if f.ParentID == "" || seen[f.ParentID] {
				break
			}
			seen[f.ParentID] = true
			f = Folder{Name: f.ParentID}
		}
	}
	orderFolders(fs)
	return fs
}

// Gmail's label names carry the path, but only opaque label IDs may be
// sent to the API. Resolve all real parents before creating missing ones.
func gmailLabelHierarchy(labels []Folder) []Folder {
	ids := map[string]string{}
	for _, f := range labels {
		ids[f.Display] = f.Name
	}
	for i := 0; i < len(labels); i++ {
		path := labels[i].Display
		j := strings.LastIndexByte(path, '/')
		if j <= 0 || j == len(path)-1 {
			continue
		}
		parent := path[:j]
		if ids[parent] == "" {
			ids[parent] = "\x00label:" + parent
			labels = append(labels, Folder{Name: ids[parent], Display: parent})
		}
		labels[i].ParentID = ids[parent]
		labels[i].Display = path[j+1:]
	}
	return labels
}
