package gmail

import (
	"strings"
	"testing"

	"github.com/weilence/mailvell/internal/mail"
)

func TestGmailAccessError(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{403, `{"error":{"message":"private","details":[{"reason":"SERVICE_DISABLED","metadata":{"consumer":"private"}}],"errors":[{"reason":"forbidden"}]}}`, "未启用 Gmail API"},
		{403, `{"error":{"errors":[{"reason":"accessNotConfigured"}]}}`, "未启用 Gmail API"},
		{403, `{"error":{"details":[{"reason":"ACCESS_TOKEN_SCOPE_INSUFFICIENT"}]}}`, "gmail.modify"},
		{403, `{"error":{"errors":[{"reason":"insufficientPermissions"}]}}`, "重新授权"},
		{403, `{"error":{"errors":[{"reason":"domainPolicy"}]}}`, "管理员"},
		{403, `{"error":{"errors":[{"reason":"dailyLimitExceeded"}]}}`, "配额"},
		{403, `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`, "频繁"},
		{403, `{"error":{"errors":[{"reason":"private"}]}}`, "HTTP 403"},
		{429, "private", "HTTP 429"},
	} {
		got := gmailAccessError(tc.status, strings.NewReader(tc.body)).Error()
		if !strings.Contains(got, tc.want) || strings.Contains(got, "private") {
			t.Errorf("wanted %q, got %q", tc.want, got)
		}
	}
}

func TestGmailLabelParents(t *testing.T) {
	fs := gmailLabelHierarchy([]mail.Folder{{Name: "Label_2", Display: "Team/Work/News", Selectable: true}, {Name: "Label_1", Display: "Team", Selectable: true}, {Name: "Label_3", Display: "Team/Work/Other", Selectable: true}})
	if len(fs) != 4 || fs[0].ParentID != fs[3].Name || fs[2].ParentID != fs[3].Name || fs[3].ParentID != "Label_1" || fs[3].Selectable || fs[0].Display != "News" || fs[0].Name != "Label_2" {
		t.Fatal(fs)
	}
}
