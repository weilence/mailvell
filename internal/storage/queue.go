package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/protocol"
)

const (
	ActionAddLabel    = "add-label"
	ActionRemoveLabel = "remove-label"
	ActionSeen        = "seen"
	ActionMove        = "move"
)

// Operation pins a local message key to the original mailbox scope. API
// adapters resolve the provider ID even after a move removed the source row.
type Operation struct {
	IMAPRemote string
	Seq        int64
	Scope      string
	AccountID  string
	Folder     string
	Validity   uint32
	UID        mail.LocalID
	Action     string
	Target     string
	Failed     bool
	Reason     string
}

// EnqueueOperation stores the intent and applies it to the cache in one
// transaction. Seen targets "true" or "false"; move targets a folder name.
func (c *Cache) EnqueueOperation(ctx context.Context, a account.Account, folder string, s mail.Summary, action, target string) (Operation, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Operation{}, err
	}
	defer tx.Rollback()
	op, err := enqueueOperationTx(ctx, tx, a, folder, s, action, target)
	if err != nil {
		return Operation{}, err
	}
	if err = tx.Commit(); err != nil {
		return Operation{}, err
	}
	return op, nil
}

// EnqueueSeen stores the entire local selection atomically. Replay and remote
// failures still use individual operations, just like a single-message edit.
func (c *Cache) EnqueueSeen(ctx context.Context, a account.Account, folder string, items []mail.Summary, seen bool) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if _, err = enqueueOperationTx(ctx, tx, a, folder, item, ActionSeen, strconv.FormatBool(seen)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func enqueueOperationTx(ctx context.Context, tx *sql.Tx, a account.Account, folder string, s mail.Summary, action, target string) (Operation, error) {
	op := Operation{Scope: Scope(a), AccountID: a.ID, Folder: folder, Validity: s.Validity, UID: s.UID, Action: action, Target: target}
	if folder == "" || s.Validity == 0 || s.UID == 0 {
		return Operation{}, errors.New("操作缺少邮件所在的文件夹、UIDVALIDITY 或 UID")
	}
	switch action {
	case ActionAddLabel, ActionRemoveLabel:
		if a.Protocol() != account.Gmail || target == "" || strings.ContainsAny(target, " \r\n\t") {
			return Operation{}, protocol.ErrInvalidTarget
		}
	case ActionSeen:
		seen, err := strconv.ParseBool(target)
		if err != nil {
			return Operation{}, fmt.Errorf("无效的已读状态 %q", target)
		}
		op.Target = strconv.FormatBool(seen)
	case ActionMove:
		if target == "" || target == folder {
			return Operation{}, errors.New("移动目标不能为空，也不能与源文件夹相同")
		}
	default:
		return Operation{}, fmt.Errorf("未知的待同步操作 %q", action)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO operations(scope,account_id,folder,validity,uid,action,target,created)
 VALUES(?,?,?,?,?,?,?,?)`, op.Scope, op.AccountID, op.Folder, op.Validity, uint32(op.UID), op.Action, op.Target, time.Now().UnixNano())
	if err != nil {
		return Operation{}, err
	}
	if op.Seq, err = res.LastInsertId(); err != nil {
		return Operation{}, err
	}
	if s.IMAP != nil {
		if s.RemoteID == "" {
			return Operation{}, protocol.ErrInvalidTarget
		}
		op.IMAPRemote = s.RemoteID
		if _, err = tx.ExecContext(ctx, "INSERT INTO gmail_imap_operations VALUES(?,?)", op.Seq, s.RemoteID); err != nil {
			return Operation{}, err
		}
	}
	if err = applyOperationTx(ctx, tx, op); err != nil {
		return Operation{}, err
	}
	return op, nil
}

func applyOperationTx(ctx context.Context, tx *sql.Tx, op Operation) error {
	// The empty storage folder identifies an account-wide row. An
	// IMAP scope can only match the exact source folder.
	var folder string
	var data []byte
	err := tx.QueryRowContext(ctx, "SELECT folder,summary FROM messages WHERE scope=? AND folder IN ('',?) AND validity=? AND uid=?", op.Scope, op.Folder, op.Validity, op.UID).Scan(&folder, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	shared := folder == ""
	if op.IMAPRemote != "" && !shared {
		return nil
	}
	if !shared && op.Action == ActionMove {
		_, err = tx.ExecContext(ctx, "DELETE FROM messages WHERE scope=? AND folder=? AND validity=? AND uid=?", op.Scope, folder, op.Validity, op.UID)
		return err
	}
	var s mail.Summary
	if err = json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s.IMAP != nil && s.RemoteID != op.IMAPRemote {
		return nil
	}
	switch op.Action {
	case ActionSeen:
		s.Seen, err = strconv.ParseBool(op.Target)
		if err != nil {
			return err
		}
		if shared && s.IMAP == nil && s.GraphFolder == "" {
			s.SetLabel("UNREAD", !s.Seen)
		}
	case ActionAddLabel, ActionRemoveLabel:
		s.SetLabel(op.Target, op.Action == ActionAddLabel)
	case ActionMove:
		if s.GraphFolder != "" {
			s.GraphFolder = op.Target
		} else if s.IMAP != nil {
			if err = projectIMAPMove(ctx, tx, op, &s); err != nil {
				return err
			}
		} else {
			s.ApplyGmailMove(op.Folder, op.Target)
		}
	default:
		return fmt.Errorf("未知的待同步操作 %q", op.Action)
	}
	if shared {
		return putSharedSummary(ctx, tx, op.Scope, s)
	}
	data, err = json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE messages SET summary=? WHERE scope=? AND folder=? AND validity=? AND uid=?", data, op.Scope, folder, op.Validity, op.UID)
	return err
}

func scanOperation(scan func(...any) error) (Operation, error) {
	var op Operation
	var uid uint32
	var failed bool
	err := scan(&op.Seq, &op.Scope, &op.AccountID, &op.Folder, &op.Validity, &uid, &op.Action, &op.Target, &failed, &op.Reason, &op.IMAPRemote)
	op.UID = mail.LocalID(uid)
	op.Failed = failed
	return op, err
}

func (c *Cache) Operations(ctx context.Context) ([]Operation, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT seq,scope,account_id,folder,validity,uid,action,target,failed,reason,COALESCE(remote,'')
 FROM operations LEFT JOIN gmail_imap_operations USING(seq) ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Operation
	for rows.Next() {
		op, err := scanOperation(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// QueueStats reports pending and failed counts and the distinct reasons of
// failed operations, so the status bar can explain what still needs action.
func (c *Cache) QueueStats(ctx context.Context) (pending, failed int, reason string, err error) {
	rows, err := c.db.QueryContext(ctx, "SELECT failed,reason FROM operations ORDER BY seq")
	if err != nil {
		return 0, 0, "", err
	}
	defer rows.Close()
	var reasons []string
	seen := map[string]bool{}
	for rows.Next() {
		var isFailed bool
		var text string
		if err = rows.Scan(&isFailed, &text); err != nil {
			return 0, 0, "", err
		}
		if !isFailed {
			pending++
			continue
		}
		failed++
		if text != "" && !seen[text] {
			seen[text] = true
			reasons = append(reasons, text)
		}
	}
	if err = rows.Err(); err != nil {
		return 0, 0, "", err
	}
	return pending, failed, strings.Join(reasons, "；"), nil
}

// CompleteOperation removes an executed intent and reapplies its result to the
// cache, healing any server refresh that raced with it. Missing rows are fine.
func (c *Cache) CompleteOperation(ctx context.Context, op Operation) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM operations WHERE seq=?", op.Seq); err != nil {
		return err
	}
	if err = applyOperationTx(ctx, tx, op); err != nil {
		return err
	}
	return tx.Commit()
}

// FailOperation keeps the intent with its reason and stops automatic replay.
func (c *Cache) FailOperation(ctx context.Context, op Operation, reason string) error {
	_, err := c.db.ExecContext(ctx, "UPDATE operations SET failed=1, reason=? WHERE seq=?", reason, op.Seq)
	return err
}

func (c *Cache) RetryFailed(ctx context.Context) error {
	_, err := c.db.ExecContext(ctx, "UPDATE operations SET failed=0, reason='' WHERE failed<>0")
	return err
}

func (c *Cache) AbandonOperation(ctx context.Context, seq int64) error {
	_, err := c.db.ExecContext(ctx, "DELETE FROM operations WHERE seq=?", seq)
	return err
}

func (c *Cache) AbandonFailed(ctx context.Context) error {
	_, err := c.db.ExecContext(ctx, "DELETE FROM operations WHERE failed<>0")
	return err
}

// ReapplyQueue overlays every queued intent of an account on its cached page.
// A refresh may briefly bring back stale flags or a moved message; applying
// this before reading the page keeps the optimistic state authoritative.
func (c *Cache) ReapplyQueue(ctx context.Context, a account.Account) error {
	rows, err := c.db.QueryContext(ctx, `SELECT seq,scope,account_id,folder,validity,uid,action,target,failed,reason,COALESCE(remote,'')
 FROM operations LEFT JOIN gmail_imap_operations USING(seq) WHERE scope=? ORDER BY seq`, Scope(a))
	if err != nil {
		return err
	}
	var ops []Operation
	for rows.Next() {
		op, err := scanOperation(rows.Scan)
		if err != nil {
			rows.Close()
			return err
		}
		ops = append(ops, op)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(ops) == 0 {
		return nil
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, op := range ops {
		if err = applyOperationTx(ctx, tx, op); err != nil {
			return err
		}
	}
	return tx.Commit()
}
