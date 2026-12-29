package operations

import (
	"errors"
	"testing"

	"github.com/weilence/mailvell/internal/mailcache"
	"github.com/weilence/mailvell/internal/protocol"
)

func TestOperationTargetAcrossFolders(t *testing.T) {
	first := mailcache.Operation{Scope: "a", Folder: "INBOX", Validity: 1, UID: 2}
	second := first
	second.Folder = "Archive"
	if operationTarget(first, false) == operationTarget(second, false) {
		t.Fatal("ordinary IMAP UIDs are folder-local")
	}
	if operationTarget(first, true) != operationTarget(second, true) {
		t.Fatal("Gmail API labels should share a target")
	}
	first.IMAPRemote, second.IMAPRemote = "123", "123"
	second.Validity, second.UID = 3, 4
	if operationTarget(first, false) != operationTarget(second, false) {
		t.Fatal("Gmail IMAP views should share the provider message ID")
	}
	second.Scope = "b"
	if operationTarget(first, false) == operationTarget(second, false) {
		t.Fatal("different accounts should never share a target")
	}
}

func TestQueueFailureReasons(t *testing.T) {
	op := mailcache.Operation{Folder: "INBOX", Target: "Archive"}
	cases := []struct {
		err  error
		want string
	}{
		{&protocol.PermanentError{Err: protocol.ErrMailboxChanged}, "文件夹「INBOX」已更新（UIDVALIDITY 已变化），请刷新后重试"},
		{&protocol.PermanentError{Err: protocol.ErrUnsupportedMove}, "服务器不支持安全移动（需要 MOVE 或 UIDPLUS）"},
		{&protocol.PermanentError{Err: protocol.ErrFolderMissing}, "目标文件夹不存在：Archive"},
		{&protocol.PermanentError{Err: protocol.ErrSourceFolderMissing}, "源文件夹不存在或已更名：INBOX"},
		{&protocol.PermanentError{Err: protocol.ErrAuthFailed}, "登录失败，请检查账户设置和授权码"},
		{&protocol.PermanentError{Err: protocol.ErrInvalidTarget}, "邮件标识或目标无效：invalid message target"},
		{errors.New("smtp unavailable"), "服务器拒绝操作 · smtp unavailable"},
	}
	for _, tc := range cases {
		if got := queueFailureReason(tc.err, op); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.err, got, tc.want)
		}
	}
}
