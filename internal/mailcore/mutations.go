package mailcore

import (
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// SetSeen sets the target flag explicitly. Messages already gone from the
// source folder are treated as complete so a replay after a timeout or a
// concurrent move has no second side effect.
func (c Client) imapSeen(ctx context.Context, a account.Account, folder string, s mail.Summary, seen bool) error {
	if folder == "" || s.Validity == 0 || s.UID == 0 {
		return permanent(fmt.Errorf("%w: folder, UIDVALIDITY and UID are required", ErrInvalidTarget))
	}
	if s.RemoteID != "" {
		resolved, err := c.gmailTarget(ctx, a, folder, s)
		if err != nil || resolved.UID == 0 {
			return err
		}
		s = resolved
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, nil).Wait()
	if err != nil {
		if missingFolder(err) {
			return permanent(fmt.Errorf("%w: %s", ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return permanent(fmt.Errorf("%w: expected %d, server has %d", ErrMailboxChanged, s.Validity, sel.UIDValidity))
	}
	data, err := cl.Fetch(imap.UIDSetNum(imap.UID(s.UID)), &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil {
		return commandError(err)
	}
	found, current := false, false
	for _, m := range data {
		if m.UID != imap.UID(s.UID) {
			continue
		}
		found = true
		for _, f := range m.Flags {
			if f == imap.FlagSeen {
				current = true
			}
		}
	}
	if !found || current == seen {
		return nil
	}
	op := imap.StoreFlagsAdd
	if !seen {
		op = imap.StoreFlagsDel
	}
	return commandError(cl.Store(imap.UIDSetNum(imap.UID(s.UID)), &imap.StoreFlags{Op: op, Flags: []imap.Flag{imap.FlagSeen}, Silent: true}, nil).Close())
}

// Move checks the source folder UIDVALIDITY, the target folder and the source
// UID before moving. A missing source UID is complete: a replay after a
// timeout finds nothing left to move and never repeats a side effect.
func (c Client) imapMove(ctx context.Context, a account.Account, folder string, s mail.Summary, dest string) error {
	if folder == "" || dest == "" || s.Validity == 0 || s.UID == 0 {
		return permanent(fmt.Errorf("%w: source, destination and message identity are required", ErrInvalidTarget))
	}
	if dest == folder {
		return permanent(fmt.Errorf("%w: source and destination are the same", ErrInvalidTarget))
	}
	if s.RemoteID != "" {
		resolved, err := c.gmailTarget(ctx, a, folder, s)
		if err != nil || resolved.UID == 0 {
			return err
		}
		s = resolved
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	sel, err := cl.Select(folder, nil).Wait()
	if err != nil {
		if missingFolder(err) {
			return permanent(fmt.Errorf("%w: %s", ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return permanent(fmt.Errorf("%w: expected %d, server has %d", ErrMailboxChanged, s.Validity, sel.UIDValidity))
	}
	if !cl.Caps().Has(imap.CapMove) && !cl.Caps().Has(imap.CapUIDPlus) {
		return permanent(ErrUnsupportedMove)
	}
	folders, err := cl.List("", "*", nil).Collect()
	if err != nil {
		return commandError(err)
	}
	exists := false
	for _, f := range folders {
		if f.Mailbox == dest || (strings.EqualFold(dest, "INBOX") && strings.EqualFold(f.Mailbox, "INBOX")) {
			exists = true
			break
		}
	}
	if !exists {
		return permanent(fmt.Errorf("%w: %s", ErrFolderMissing, dest))
	}
	data, err := cl.Fetch(imap.UIDSetNum(imap.UID(s.UID)), &imap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return commandError(err)
	}
	found := false
	for _, m := range data {
		if m.UID == imap.UID(s.UID) {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	_, err = cl.Move(imap.UIDSetNum(imap.UID(s.UID)), dest).Wait()
	return commandError(err)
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
