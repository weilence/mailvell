package mail

import "strings"

type Folder struct {
	AccountView bool `json:"AccountView,omitempty"`
	Label       bool
	NoMove      bool
	Display     string
	Unseen      uint32 `json:"-"`
	CountKnown  bool   `json:"-"`
	Name        string // Stable remote ID or IMAP path, never a translated label.
	Selectable  bool
	ParentID    string // Parent's Name, empty at the root.
	Role        FolderRole
}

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

// DisplayRole allows conventional root names to supply icons and ordering.
// Never use a guessed role in preference to an explicit SPECIAL-USE target.
func (f Folder) DisplayRole() FolderRole {
	if f.Role != "" || f.ParentID != "" || f.Display != "" {
		return f.Role
	}
	return SystemRole(f.Name)
}

func SystemRole(name string) FolderRole {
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

func SharedViews(fs []Folder) bool { return len(fs) > 0 && fs[0].AccountView }
