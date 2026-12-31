package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/weilence/mailvell/internal/mail"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

// MaxDraftAttachmentBytes is the total attachment limit shared by the
// composer, the MIME builder and locally persisted drafts.
const MaxDraftAttachmentBytes = 18 << 20

// DraftSource links an inline draft to the specific mailbox row it came from.
// Message-ID alone can be absent or shared by copies of a message.
type DraftSource struct {
	Scope, Folder, RemoteID, MessageID, Sent string
	Validity, UID                            uint32
}

type replyContext struct {
	InReplyTo, References, RemoteThread string
	Source                              DraftSource
	QuoteBytes                          int
}

// Draft is one unsent local message. Attachments are stored with the draft
// row so they can never be collected by the message body cache. Account and
// sender signatures let recovery detect deleted or changed identities
// instead of silently sending as someone else.
type Draft struct {
	RemoteThread     string
	ID               string
	AccountID        string
	SenderID         string
	AccountSignature string
	SenderSignature  string
	Mode             string
	InReplyTo        string
	References       string
	To               string
	Cc               string
	Bcc              string
	Subject          string
	Body             string
	Inline           bool
	Source           DraftSource
	QuoteBytes       int
	Attachments      []mail.Attachment
	Created          int64
	Updated          int64
}

func validateDraft(d Draft) error {
	if d.AccountID == "" {
		return errors.New("草稿缺少所属账户")
	}
	total := 0
	for _, f := range d.Attachments {
		total += len(f.Data)
		if total > MaxDraftAttachmentBytes {
			return errors.New("草稿附件总计超过 18 MiB")
		}
	}
	return nil
}

// SaveDraft inserts a new draft or updates an existing one with the same ID.
// Every save moves the draft to the front of the recency list. Created is
// preserved for updates; Updated is set to the save time.
func (c *Cache) SaveDraft(ctx context.Context, d Draft) (Draft, error) {
	if err := validateDraft(d); err != nil {
		return Draft{}, err
	}
	if d.ID == "" {
		d.ID = mc.NewID()
	}
	attachments, err := json.Marshal(d.Attachments)
	if err != nil {
		return Draft{}, fmt.Errorf("草稿附件编码失败: %w", err)
	}
	now := time.Now().UnixNano()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	var position int64
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),0)+1 FROM drafts").Scan(&position); err != nil {
		return Draft{}, err
	}
	var created int64
	err = tx.QueryRowContext(ctx, "SELECT created FROM drafts WHERE id=?", d.ID).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		created = now
	} else if err != nil {
		return Draft{}, err
	}
	d.Created, d.Updated = created, now
	inline := 0
	if d.Inline {
		inline = 1
	}
	encodedReply := d.InReplyTo
	if d.References != "" || d.RemoteThread != "" || d.Source.UID != 0 {
		encoded, err := json.Marshal(replyContext{d.InReplyTo, d.References, d.RemoteThread, d.Source, d.QuoteBytes})
		if err != nil {
			return Draft{}, err
		}
		encodedReply = string(encoded)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO drafts(
 id,position,account_id,sender_id,account_signature,sender_signature,mode,in_reply_to,
 to_addr,cc,bcc,subject,body,inline_origin,attachments,created,updated)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET
 position=excluded.position,account_id=excluded.account_id,sender_id=excluded.sender_id,
 account_signature=excluded.account_signature,sender_signature=excluded.sender_signature,
 mode=excluded.mode,in_reply_to=excluded.in_reply_to,to_addr=excluded.to_addr,
 cc=excluded.cc,bcc=excluded.bcc,subject=excluded.subject,body=excluded.body,
 inline_origin=excluded.inline_origin,attachments=excluded.attachments,updated=excluded.updated`,
		d.ID, position, d.AccountID, d.SenderID, d.AccountSignature, d.SenderSignature,
		d.Mode, encodedReply, d.To, d.Cc, d.Bcc, d.Subject, d.Body, inline, attachments,
		d.Created, d.Updated); err != nil {
		return Draft{}, err
	}
	if err = tx.Commit(); err != nil {
		return Draft{}, err
	}
	return d, nil
}

type draftScanner interface {
	Scan(dest ...any) error
}

func scanDraft(scan draftScanner) (Draft, error) {
	var d Draft
	var inline bool
	var attachments []byte
	var encodedReply string
	if err := scan.Scan(&d.ID, &d.AccountID, &d.SenderID, &d.AccountSignature,
		&d.SenderSignature, &d.Mode, &encodedReply, &d.To, &d.Cc, &d.Bcc,
		&d.Subject, &d.Body, &inline, &attachments, &d.Created, &d.Updated); err != nil {
		return Draft{}, err
	}
	// The existing in_reply_to column stores the complete reply context as
	// JSON when a reference chain or provider thread ID is available.
	d.InReplyTo = encodedReply
	if len(encodedReply) > 0 && encodedReply[0] == '{' {
		var context replyContext
		if err := json.Unmarshal([]byte(encodedReply), &context); err != nil {
			return Draft{}, err
		}
		d.InReplyTo, d.References, d.RemoteThread = context.InReplyTo, context.References, context.RemoteThread
		d.Source, d.QuoteBytes = context.Source, context.QuoteBytes
	}
	d.Inline = inline
	if err := json.Unmarshal(attachments, &d.Attachments); err != nil {
		return Draft{}, fmt.Errorf("草稿「%s」的附件读取失败: %w", titleOrEmpty(d.Subject), err)
	}
	total := 0
	for _, f := range d.Attachments {
		total += len(f.Data)
		if total > MaxDraftAttachmentBytes {
			return Draft{}, fmt.Errorf("草稿「%s」的附件总计超过 18 MiB", titleOrEmpty(d.Subject))
		}
	}
	return d, nil
}

func titleOrEmpty(subject string) string {
	if subject == "" {
		return "无主题"
	}
	return subject
}

const draftColumns = `id,account_id,sender_id,account_signature,sender_signature,mode,
 in_reply_to,to_addr,cc,bcc,subject,body,inline_origin,attachments,created,updated`

// Drafts lists locally saved drafts, newest save first. An empty accountID
// lists every account. A row whose attachments cannot be decoded is reported
// while the remaining drafts are still returned.
func (c *Cache) Drafts(ctx context.Context, accountID string) ([]Draft, error) {
	query := "SELECT " + draftColumns + " FROM drafts"
	var args []any
	if accountID != "" {
		query += " WHERE account_id=?"
		args = append(args, accountID)
	}
	query += " ORDER BY position DESC, id DESC"
	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	var readErrs []error
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			// Decoding one broken row must not hide the other local drafts.
			if rows.Err() != nil {
				return out, errors.Join(append(readErrs, rows.Err())...)
			}
			readErrs = append(readErrs, err)
			continue
		}
		out = append(out, d)
	}
	if err = rows.Err(); err != nil {
		readErrs = append(readErrs, err)
	}
	return out, errors.Join(readErrs...)
}

// Draft returns one locally saved draft by ID.
func (c *Cache) Draft(ctx context.Context, id string) (Draft, error) {
	d, err := scanDraft(c.db.QueryRowContext(ctx, "SELECT "+draftColumns+" FROM drafts WHERE id=?", id))
	if err != nil {
		return Draft{}, err
	}
	return d, nil
}

// DeleteDraft removes a local draft. Deleting an already missing draft is
// harmless so send and discard cleanup can be retried safely.
func (c *Cache) DeleteDraft(ctx context.Context, id string) error {
	_, err := c.db.ExecContext(ctx, "DELETE FROM drafts WHERE id=?", id)
	return err
}
