package cli

import "testing"

func TestMailListInboxAndUnread(t *testing.T) {
	checkUsage(t, "mail", "list", "extra")
	f := newQueryFixture(t)
	got := f.list(t, "mail", "list", "--unread", "--after", "2026-01-04")
	if len(got.Items) != 1 || got.Items[0].Subject != "one INBOX 合同" || got.Items[0].Unread == nil || !*got.Items[0].Unread {
		t.Fatal(got)
	}
}
