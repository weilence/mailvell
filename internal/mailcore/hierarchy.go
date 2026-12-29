package mailcore

import (
	"cmp"
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mail"
)

var folderPriority = map[mail.FolderRole]int{
	mail.RoleInbox: 1, mail.RoleStarred: 2, mail.RoleImportant: 3, mail.RoleSent: 4, mail.RoleDrafts: 5, mail.RoleArchive: 6, mail.RoleAll: 7, mail.RoleJunk: 8, mail.RoleTrash: 9,
	"": 10,
}

func orderFolders(fs []mail.Folder) {
	slices.SortStableFunc(fs, func(a, b mail.Folder) int {
		if d := cmp.Compare(folderPriority[a.DisplayRole()], folderPriority[b.DisplayRole()]); d != 0 {
			return d
		}
		return strings.Compare(cmp.Or(a.Display, a.Name), cmp.Or(b.Display, b.Name))
	})
}

func imapRole(name string, attrs []imap.MailboxAttr) mail.FolderRole {
	if strings.EqualFold(name, "INBOX") {
		return mail.RoleInbox
	}
	for _, attr := range attrs {
		switch strings.ToLower(string(attr)) {
		case "\\sent":
			return mail.RoleSent
		case "\\drafts":
			return mail.RoleDrafts
		case "\\trash":
			return mail.RoleTrash
		case "\\archive":
			return mail.RoleArchive
		case "\\junk":
			return mail.RoleJunk
		case "\\flagged":
			return mail.RoleStarred
		case "\\important":
			return mail.RoleImportant
		case "\\all":
			return mail.RoleAll
		}
	}
	return ""
}

func googleRoot(name string) bool {
	return strings.EqualFold(name, "[Gmail]") || strings.EqualFold(name, "[Google Mail]")
}

// IMAPFolders uses the delimiter from each LIST response. A NIL delimiter
// means the complete name is literal, even when it contains '/' or '.'.
func IMAPFolders(host string, data []*imap.ListData) []mail.Folder {
	google := strings.EqualFold(host, "imap.gmail.com") || strings.EqualFold(host, "imap.googlemail.com")
	fs := make([]mail.Folder, 0, len(data))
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
		f := mail.Folder{Name: d.Mailbox, Selectable: true, Role: imapRole(d.Mailbox, d.Attrs)}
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
				f.Role = mail.SystemRole(f.Display)
			}
			fs = append(fs, f)
			if f.ParentID == "" || seen[f.ParentID] {
				break
			}
			seen[f.ParentID] = true
			f = mail.Folder{Name: f.ParentID}
		}
	}
	orderFolders(fs)
	return fs
}

// Gmail's label names carry the path, but only opaque label IDs may be
// sent to the API. Resolve all real parents before creating missing ones.
func gmailLabelHierarchy(labels []mail.Folder) []mail.Folder {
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
			labels = append(labels, mail.Folder{Name: ids[parent], Display: parent})
		}
		labels[i].ParentID = ids[parent]
		labels[i].Display = path[j+1:]
	}
	return labels
}
