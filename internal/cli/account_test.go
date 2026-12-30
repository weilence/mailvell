package cli

import "testing"

func TestAccountListAuthorizedOnly(t *testing.T) {
	checkUsage(t, "account", "list", "extra")
	f := newQueryFixture(t)
	for _, args := range [][]string{{"account", "list", "--json"}, {"account", "--account", f.allowed.ID, "--json", "list"}} {
		var got page
		if err := f.execute(t, &got, args...); err != nil {
			t.Fatal(err)
		}
		if len(got.Items) != 1 || got.Items[0].ID != f.allowed.ID || got.Items[0].Email != f.allowed.Email {
			t.Fatal(got)
		}
	}
}
