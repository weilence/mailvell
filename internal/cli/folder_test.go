package cli

import "testing"

func TestFolderListExcludesDrafts(t *testing.T) {
	checkUsage(t, "folder", "list", "--unread")
	f := newQueryFixture(t)
	var got page
	if err := f.execute(t, &got, "folder", "--account", f.allowed.ID, "--json", "list"); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].ID != "INBOX" || got.Items[0].Account != f.allowed.ID {
		t.Fatal(got)
	}
}
