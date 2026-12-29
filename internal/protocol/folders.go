package protocol

import (
	"cmp"
	"slices"
	"strings"

	"github.com/weilence/mailvell/internal/mail"
)

var folderPriority = map[mail.FolderRole]int{
	mail.RoleInbox: 1, mail.RoleStarred: 2, mail.RoleImportant: 3, mail.RoleSent: 4, mail.RoleDrafts: 5, mail.RoleArchive: 6, mail.RoleAll: 7, mail.RoleJunk: 8, mail.RoleTrash: 9,
	"": 10,
}

func OrderFolders(fs []mail.Folder) {
	slices.SortStableFunc(fs, func(a, b mail.Folder) int {
		if d := cmp.Compare(folderPriority[a.DisplayRole()], folderPriority[b.DisplayRole()]); d != 0 {
			return d
		}
		return strings.Compare(cmp.Or(a.Display, a.Name), cmp.Or(b.Display, b.Name))
	})
}

func Special(fs []mail.Folder, role string) string {
	for _, f := range fs {
		if !f.Selectable {
			continue
		}
		if role == "archive" && (f.Name == mail.GmailAll || f.AccountView) && f.Role == mail.RoleAll {
			return f.Name
		}
		if role != "" && f.Role == mail.FolderRole(role) {
			return f.Name
		}
	}
	for _, f := range fs {
		for _, n := range map[string][]string{"sent": {"sent", "sent items", "sent messages", "已发送", "已发送邮件"}, "archive": {"archive", "archives", "归档"}, "trash": {"trash", "deleted items", "已删除", "废纸篓"}}[role] {
			if f.Selectable && strings.EqualFold(f.Name, n) {
				return f.Name
			}
		}
	}
	return ""
}
