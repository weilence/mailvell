package mailcore

import (
	"slices"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/mail"
)

func TestIMAPFolderMetadata(t *testing.T) {
	count := uint32(7)
	data := []*imap.ListData{
		{Mailbox: "Sync Issues/Conflicts", Delim: '/'},
		{Mailbox: "Sync Issues", Delim: '/', Attrs: []imap.MailboxAttr{"\\HasChildren"}},
		{Mailbox: "Projects/Work/News", Delim: '/', Status: &imap.StatusData{NumUnseen: &count}},
		{Mailbox: "Projects", Delim: '/', Attrs: []imap.MailboxAttr{"\\Noselect"}},
		{Mailbox: "INBOX", Delim: '/'},
		{Mailbox: "Projects/Logs", Delim: '/', Attrs: []imap.MailboxAttr{"\\Sent"}},
		{Mailbox: "Trash", Delim: '/', Attrs: []imap.MailboxAttr{"\\Noselect", "\\Trash"}},
		{Mailbox: "Team.News", Delim: '.'},
		{Mailbox: "Team/News"},
	}
	fs := IMAPFolders("outlook.office365.com", data)
	byID := map[string]mail.Folder{}
	for _, f := range fs {
		byID[f.Name] = f
	}
	if len(fs) != len(data)+2 || fs[0].Role != mail.RoleInbox || byID["Sync Issues"].Role != "" || fs[len(fs)-1].Name == "Sync Issues" || !byID["Sync Issues"].Selectable || byID["Sync Issues/Conflicts"].ParentID != "Sync Issues" {
		t.Fatal(fs)
	}
	if byID["Projects"].Selectable || byID["Projects/Work"].Selectable || byID["Projects/Work"].ParentID != "Projects" || byID["Projects/Work/News"].Unseen != count {
		t.Fatal(fs)
	}
	if byID["Team.News"].ParentID != "Team" || byID["Team/News"].ParentID != "" || Special(fs, "sent") != "Projects/Logs" || Special(fs, "trash") != "" {
		t.Fatal(fs)
	}
	if !slices.Equal(fs, IMAPFolders("imap.example.org", data)) {
		t.Fatal("renamed ordinary folder")
	}
}

func TestGmailLabelParents(t *testing.T) {
	fs := gmailLabelHierarchy([]mail.Folder{{Name: "Label_2", Display: "Team/Work/News", Selectable: true}, {Name: "Label_1", Display: "Team", Selectable: true}, {Name: "Label_3", Display: "Team/Work/Other", Selectable: true}})
	if len(fs) != 4 || fs[0].ParentID != fs[3].Name || fs[2].ParentID != fs[3].Name || fs[3].ParentID != "Label_1" || fs[3].Selectable || fs[0].Display != "News" || fs[0].Name != "Label_2" {
		t.Fatal(fs)
	}
}
