package imap

import (
	"context"
	"fmt"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

// SetSeen sets the target flag explicitly. Messages already gone from the
// source folder are treated as complete so a replay after a timeout or a
// concurrent move has no second side effect.
func (c Client) SetSeen(ctx context.Context, a account.Account, folder string, s mail.Summary, seen bool) error {
	if folder == "" || s.Validity == 0 || s.UID == 0 {
		return protocol.Permanent(fmt.Errorf("%w: folder, UIDVALIDITY and UID are required", protocol.ErrInvalidTarget))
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
			return protocol.Permanent(fmt.Errorf("%w: %s", protocol.ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return protocol.Permanent(fmt.Errorf("%w: expected %d, server has %d", protocol.ErrMailboxChanged, s.Validity, sel.UIDValidity))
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
func (c Client) Move(ctx context.Context, a account.Account, folder string, s mail.Summary, dest string) error {
	if folder == "" || dest == "" || s.Validity == 0 || s.UID == 0 {
		return protocol.Permanent(fmt.Errorf("%w: source, destination and message identity are required", protocol.ErrInvalidTarget))
	}
	if dest == folder {
		return protocol.Permanent(fmt.Errorf("%w: source and destination are the same", protocol.ErrInvalidTarget))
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
			return protocol.Permanent(fmt.Errorf("%w: %s", protocol.ErrSourceFolderMissing, folder))
		}
		return commandError(err)
	}
	if sel.UIDValidity != s.Validity {
		return protocol.Permanent(fmt.Errorf("%w: expected %d, server has %d", protocol.ErrMailboxChanged, s.Validity, sel.UIDValidity))
	}
	if !cl.Caps().Has(imap.CapMove) && !cl.Caps().Has(imap.CapUIDPlus) {
		return protocol.Permanent(protocol.ErrUnsupportedMove)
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
		return protocol.Permanent(fmt.Errorf("%w: %s", protocol.ErrFolderMissing, dest))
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
