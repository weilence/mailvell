package outbox

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestQueueFailureReasons(t *testing.T) {
	op := mailcache.Operation{Folder: "INBOX", Target: "Archive"}
	cases := []struct {
		err  error
		want string
	}{
		{&mc.PermanentError{Err: mc.ErrMailboxChanged}, "文件夹「INBOX」已更新（UIDVALIDITY 已变化），请刷新后重试"},
		{&mc.PermanentError{Err: mc.ErrUnsupportedMove}, "服务器不支持安全移动（需要 MOVE 或 UIDPLUS）"},
		{&mc.PermanentError{Err: mc.ErrFolderMissing}, "目标文件夹不存在：Archive"},
		{&mc.PermanentError{Err: mc.ErrSourceFolderMissing}, "源文件夹不存在或已更名：INBOX"},
		{&mc.PermanentError{Err: mc.ErrAuthFailed}, "登录失败，请检查账户设置和授权码"},
		{&mc.PermanentError{Err: mc.ErrInvalidTarget}, "邮件标识或目标无效：invalid message target"},
		{errors.New("smtp unavailable"), "服务器拒绝操作 · smtp unavailable"},
	}
	for _, tc := range cases {
		if got := queueFailureReason(tc.err, op); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestPendingArchiveStackAndRestore(t *testing.T) {
	dir := t.TempDir()
	disk, err := mailcache.Open(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	ac := mc.Account{ID: "work", Name: "Work", Email: "work@example.org"}
	identity := ac.DefaultSender()
	cfg := mc.Config{Accounts: []mc.Account{ac}}
	id, err := disk.QueueSent(context.Background(), ac, identity, []byte("raw"))
	if err != nil {
		t.Fatal(err)
	}
	service := New(Options{
		Cache:  func() *mailcache.Cache { return disk },
		Config: cfg,
	})
	if err := service.RestorePending(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := service.Pending()
	if got == nil || got.ID != id || got.Account.ID != ac.ID || got.Identity.ID != identity.ID {
		t.Fatalf("restored pending archive = %+v", got)
	}
	if !service.HasPending() {
		t.Fatal("restored archive did not register")
	}
	// A session-only copy is stacked on top of the durable copy.
	service.RecordArchiveFailure("", ac, identity, []byte("memory"))
	top := service.Pending()
	if top == nil || top.ID != "" || string(top.Raw) != "memory" {
		t.Fatalf("session pending archive = %+v", top)
	}
}
