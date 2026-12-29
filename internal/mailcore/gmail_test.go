package mailcore

import (
	"strings"
	"testing"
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
