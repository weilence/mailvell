package imap

import (
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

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
	protocol.OrderFolders(fs)
	return fs
}
