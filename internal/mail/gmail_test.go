package mail

import "testing"

func TestGmailMoveKeepsMatchingViews(t *testing.T) {
	for _, tc := range []struct {
		from, to, labels string
		stay             bool
		want             string
	}{
		{"ALL", "Label_2", "INBOX Label_1", true, "INBOX Label_1 Label_2"},
		{"INBOX", "ALL", "INBOX Label_1", false, "Label_1"},
		{"Label_1", "Label_2", "INBOX Label_1", false, "INBOX Label_2"},
		{"ALL", "TRASH", "INBOX", false, "INBOX TRASH"},
		{"TRASH", "ALL", "TRASH INBOX Label_1", false, "Label_1"},
		{"SPAM", "INBOX", "SPAM", false, "INBOX"},
	} {
		s := Summary{Labels: tc.labels}
		if stay := s.ApplyGmailMove(tc.from, tc.to); stay != tc.stay || s.Labels != tc.want {
			t.Errorf("%s -> %s: stay=%v, labels=%s", tc.from, tc.to, stay, s.Labels)
		}
	}
}
