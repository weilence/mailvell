package cli

import (
	"testing"

	"github.com/weilence/mailvell/internal/mailcore"
)

func TestQueryRequiresEnabledAccess(t *testing.T) {
	f := newQueryFixture(t)
	for _, group := range []string{"account", "folder", "mail"} {
		f.wantError(t, errDenied, group, "list", "--account", f.other.ID)
	}
	if _, err := f.store.PutCLI(nil, false); err != nil {
		t.Fatal(err)
	}
	f.wantError(t, errDenied, "account", "list")
}

func TestQueryRevocationBlocksOldCursorAndID(t *testing.T) {
	f := newQueryFixture(t)
	p := f.list(t, "mail", "search", "合同", "--limit", "1")
	if len(p.Items) != 1 || p.Next == nil {
		t.Fatal(p)
	}
	grant := mailcore.GrantFor(f.allowed)
	if _, err := f.store.PutCLI(&grant, false); err != nil {
		t.Fatal(err)
	}
	f.wantError(t, errDenied, "mail", "search", "合同", "--limit", "1", "--cursor", *p.Next)
	f.wantError(t, errDenied, "mail", "read", p.Items[0].ID)
}
