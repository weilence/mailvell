package cli

import "testing"

func TestMailSearchFiltersAndStableIDs(t *testing.T) {
	checkUsage(t, "mail", "search")
	checkUsage(t, "mail", "search", "x", "y")
	checkUsage(t, "mail", "search", "x", "--remote")
	f := newQueryFixture(t)
	all := f.list(t, "mail", "search", "合同")
	if len(all.Items) != 2 || all.Items[0].Account != f.allowed.ID || all.Items[0].Subject != "one INBOX 合同" {
		t.Fatal(all)
	}
	var got page
	if err := f.execute(t, &got, "mail", "--account", f.allowed.ID, "--json", "search", "合同", "--unread"); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].ID != all.Items[0].ID {
		t.Fatal(got)
	}
	filtered := f.list(t, "mail", "search", "--subject", "旧合同")
	if len(filtered.Items) != 1 || filtered.Items[0].ID != all.Items[1].ID {
		t.Fatal(filtered)
	}
}
