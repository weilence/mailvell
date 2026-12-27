package mailcache

import (
	"bytes"
	"database/sql"
	"errors"
	"strings"
	"testing"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func sameAttachments(got, want []mc.Attachment) bool {
	if len(got) != len(want) {
		return false
	}
	for j := range want {
		if got[j].Name != want[j].Name || !bytes.Equal(got[j].Data, want[j].Data) {
			return false
		}
	}
	return true
}

func TestDraftSaveReopenUpdateAttachmentsAndIsolation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	c := openTest(t, dir)
	var version int
	must(t, c.db.QueryRow("PRAGMA user_version").Scan(&version))
	if version != 4 {
		t.Fatalf("schema version %d, want 4", version)
	}
	first, err := c.SaveDraft(ctx, Draft{
		AccountID: "a", SenderID: "sender-a", AccountSignature: "account-sig-a", SenderSignature: "sender-sig-a",
		Mode: "回复", InReplyTo: "<first@example.org>", To: "friend@example.org", Cc: "team@example.org",
		Bcc: "private@example.org", Subject: "第一份草稿", Body: "第一行\n第二行", Inline: true,
		Attachments: []mc.Attachment{
			{Name: "报告.txt", Data: []byte{0, 1, 2, 255}},
			{Name: "空.bin", Data: nil},
		},
	})
	must(t, err)
	if first.ID == "" || first.Created == 0 || first.Updated == 0 {
		t.Fatalf("draft identity missing: %+v", first)
	}
	second, err := c.SaveDraft(ctx, Draft{
		AccountID: "b", SenderID: "sender-b", AccountSignature: "account-sig-b", SenderSignature: "sender-sig-b",
		Mode: "写邮件", Subject: "第二份草稿", Body: "账户 B",
	})
	must(t, err)
	list, err := c.Drafts(ctx, "")
	must(t, err)
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("unexpected draft order: %+v", list)
	}
	// Updating an existing draft keeps its ID and Created timestamp but moves
	// it to the front of the recency order.
	update := first
	update.Subject = "第一份草稿（已更新）"
	update.Body = "更新后的正文"
	update.Attachments = []mc.Attachment{{Name: "新版.bin", Data: bytes.Repeat([]byte{7, 8, 9}, 100)}}
	updated, err := c.SaveDraft(ctx, update)
	must(t, err)
	if updated.ID != first.ID || updated.Created != first.Created || updated.Updated < first.Updated {
		t.Fatalf("update lost identity: before=%+v after=%+v", first, updated)
	}
	list, err = c.Drafts(ctx, "")
	must(t, err)
	if len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("updated draft did not move to front: %+v", list)
	}
	// Draft attachments live in their own table row and ignore body eviction.
	c.quota = 0
	must(t, c.trim(ctx))
	beforeClose, err := c.Draft(ctx, first.ID)
	must(t, err)
	must(t, c.Close())

	reopened := openTest(t, dir)
	got, err := reopened.Draft(ctx, first.ID)
	must(t, err)
	if got.Subject != update.Subject || got.Body != update.Body || got.Mode != "回复" ||
		got.InReplyTo != "<first@example.org>" || got.To != "friend@example.org" ||
		got.Cc != "team@example.org" || got.Bcc != "private@example.org" || !got.Inline ||
		got.AccountID != "a" || got.SenderID != "sender-a" ||
		got.AccountSignature != "account-sig-a" || got.SenderSignature != "sender-sig-a" ||
		got.Created != beforeClose.Created || !sameAttachments(got.Attachments, update.Attachments) {
		t.Fatalf("draft changed across reopen: %+v", got)
	}
	all, err := reopened.Drafts(ctx, "")
	must(t, err)
	if len(all) != 2 || all[0].ID != first.ID || all[1].ID != second.ID {
		t.Fatalf("order changed across reopen: %+v", all)
	}
	accountA, err := reopened.Drafts(ctx, "a")
	must(t, err)
	if len(accountA) != 1 || accountA[0].ID != first.ID {
		t.Fatalf("account A drafts leaked or missing: %+v", accountA)
	}
	accountB, err := reopened.Drafts(ctx, "b")
	must(t, err)
	if len(accountB) != 1 || accountB[0].ID != second.ID || accountB[0].Subject != "第二份草稿" {
		t.Fatalf("account B drafts leaked or missing: %+v", accountB)
	}
	// Deleting one account's draft leaves the other account untouched.
	must(t, reopened.DeleteDraft(ctx, first.ID))
	must(t, reopened.DeleteDraft(ctx, first.ID))
	if _, err = reopened.Draft(ctx, first.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted draft still readable: %v", err)
	}
	remaining, err := reopened.Drafts(ctx, "")
	must(t, err)
	if len(remaining) != 1 || remaining[0].ID != second.ID {
		t.Fatalf("wrong drafts after delete: %+v", remaining)
	}
}

func TestDraftAttachmentLimitAndCorruptRow(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	oversize := bytes.Repeat([]byte("x"), MaxDraftAttachmentBytes+1)
	if _, err := c.SaveDraft(ctx, Draft{AccountID: "a", Attachments: []mc.Attachment{{Name: "big.bin", Data: oversize}}}); err == nil || !strings.Contains(err.Error(), "18 MiB") {
		t.Fatalf("oversize draft attachment accepted: %v", err)
	}
	good, err := c.SaveDraft(ctx, Draft{AccountID: "a", Subject: "可读取的草稿", Body: "内容", Attachments: []mc.Attachment{{Name: "ok.txt", Data: []byte("ok")}}})
	must(t, err)
	broken, err := c.SaveDraft(ctx, Draft{AccountID: "a", Subject: "损坏的草稿"})
	must(t, err)
	_, err = c.db.Exec("UPDATE drafts SET attachments=? WHERE id=?", []byte("{broken"), broken.ID)
	must(t, err)
	drafts, err := c.Drafts(ctx, "")
	if err == nil || !strings.Contains(err.Error(), "附件读取失败") {
		t.Fatalf("corrupt attachment row not reported: %v", err)
	}
	if len(drafts) != 1 || drafts[0].ID != good.ID || !sameAttachments(drafts[0].Attachments, good.Attachments) {
		t.Fatalf("valid draft hidden by corrupt row: %+v", drafts)
	}
	if _, err = c.Draft(ctx, broken.ID); err == nil || !strings.Contains(err.Error(), "附件读取失败") {
		t.Fatalf("single corrupt draft not reported: %v", err)
	}
}
