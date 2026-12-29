package mailcache

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mail"
)

func TestDraftAttachmentLimitAndCorruptRow(t *testing.T) {
	ctx := t.Context()
	c := openTest(t, t.TempDir())
	oversize := bytes.Repeat([]byte("x"), MaxDraftAttachmentBytes+1)
	if _, err := c.SaveDraft(ctx, Draft{AccountID: "a", Attachments: []mail.Attachment{{Name: "big.bin", Data: oversize}}}); err == nil || !strings.Contains(err.Error(), "18 MiB") {
		t.Fatalf("oversize draft attachment accepted: %v", err)
	}
	good, err := c.SaveDraft(ctx, Draft{AccountID: "a", Subject: "可读取的草稿", Body: "内容", Attachments: []mail.Attachment{{Name: "ok.txt", Data: []byte("ok")}}})
	must(t, err)
	broken, err := c.SaveDraft(ctx, Draft{AccountID: "a", Subject: "损坏的草稿"})
	must(t, err)
	_, err = c.db.Exec("UPDATE drafts SET attachments=? WHERE id=?", []byte("{broken"), broken.ID)
	must(t, err)
	drafts, err := c.Drafts(ctx, "")
	if err == nil || !strings.Contains(err.Error(), "附件读取失败") {
		t.Fatalf("corrupt attachment row not reported: %v", err)
	}
	if len(drafts) != 1 || drafts[0].ID != good.ID || !reflect.DeepEqual(drafts[0].Attachments, good.Attachments) {
		t.Fatalf("valid draft hidden by corrupt row: %+v", drafts)
	}
	if _, err = c.Draft(ctx, broken.ID); err == nil || !strings.Contains(err.Error(), "附件读取失败") {
		t.Fatalf("single corrupt draft not reported: %v", err)
	}
}
