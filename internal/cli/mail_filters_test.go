package cli

import "testing"

func TestFilterValidationBeforeProfileAccess(t *testing.T) {
	checkUsage(t, "mail", "list", "--limit", "101")
	checkUsage(t, "mail", "list", "--after", "bad")
	checkUsage(t, "mail", "search", "--after", "2026-02-01", "--before", "2026-01-01")
}

func TestCursorBoundToSearch(t *testing.T) {
	f := newQueryFixture(t)
	p := f.list(t, "mail", "search", "合同", "--limit", "1")
	if len(p.Items) != 1 || p.Next == nil {
		t.Fatal(p)
	}
	more := f.list(t, "mail", "search", "--limit", "1", "合同", "--cursor", *p.Next)
	if len(more.Items) != 1 || more.Next != nil || more.Items[0].ID == p.Items[0].ID {
		t.Fatal(more)
	}
	f.wantError(t, errCursor, "mail", "search", "other", "--limit", "1", "--cursor", *p.Next)
}
