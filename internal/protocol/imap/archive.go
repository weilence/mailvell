package imap

import (
	"bytes"
	"context"
	"errors"
	"net/mail"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/protocol"
)

func (c Client) Archive(ctx context.Context, a account.Account, i account.Identity, raw []byte, retry bool) error {
	if a.ID == "" || i.AccountID != a.ID {
		return errors.New("identity mailbox mismatch")
	}
	folder := i.SentFolder
	if folder == "" {
		session, err := c.NewSession(ctx, a)
		if err != nil {
			return err
		}
		fs, err := session.Folders(ctx)
		session.Close()
		if err != nil {
			return err
		}
		folder = protocol.Special(fs, "sent")
		if folder == "" {
			return errors.New("?????????")
		}
	}
	cl, err := c.connect(ctx, a)
	if err != nil {
		return err
	}
	defer cl.Close()
	if retry {
		msg, err := mail.ReadMessage(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		id := msg.Header.Get("Message-ID")
		if id == "" {
			return errors.New("missing sent message ID")
		}
		if _, err = cl.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		matches, err := cl.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: id}}}, nil).Wait()
		if err != nil {
			return err
		}
		if len(matches.AllUIDs()) > 0 {
			return nil
		}
	}
	cmd := cl.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	_, err = cmd.Write(raw)
	closeErr := cmd.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	_, err = cmd.Wait()
	return err
}
