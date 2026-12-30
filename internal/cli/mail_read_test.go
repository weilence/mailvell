package cli

import (
	"testing"

	"github.com/weilence/mailvell/internal/storage"
)

func TestMailReadSegments(t *testing.T) {
	checkUsage(t, "mail", "read")
	checkUsage(t, "mail", "read", "m_invalid", "--offset", "-1")
	f := newQueryFixture(t)
	p := f.list(t, "mail", "list")
	if len(p.Items) != 2 {
		t.Fatal(p)
	}
	f.wantError(t, errUncached, "mail", "read", p.Items[1].ID)
	var first, second record
	if err := f.execute(t, &first, "mail", "read", "--max-chars", "2", p.Items[0].ID, "--json"); err != nil {
		t.Fatal(err)
	}
	if first.Body == nil || *first.Body != "合成" || first.NextOffset == nil || *first.NextOffset != 2 || first.Truncated == nil || !*first.Truncated {
		t.Fatal(first)
	}
	if err := f.execute(t, &second, "mail", "read", p.Items[0].ID, "--offset", "2", "--json"); err != nil {
		t.Fatal(err)
	}
	if second.Body == nil || *second.Body != "正文" || second.NextOffset != nil || second.Truncated == nil || *second.Truncated {
		t.Fatal(second)
	}
}

func TestMailReadRejectsForgedIDs(t *testing.T) {
	f := newQueryFixture(t)
	for _, target := range []storage.Hit{
		{Position: storage.Position{Scope: storage.Scope(f.other), Folder: "INBOX", UID: 2, Validity: 5}},
		{Position: storage.Position{Scope: storage.Scope(f.allowed), Folder: "Drafts", UID: 2, Validity: 5}},
		{Position: storage.Position{Scope: storage.Scope(f.allowed), Folder: "INBOX", UID: 2, Validity: 4}},
	} {
		f.wantError(t, errMissing, "mail", "read", messageID(target))
	}
}
