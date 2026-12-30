package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestSkillGuidesWithoutProfile(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"skills"}, "search"},
		{[]string{"skills", "get", "search"}, searchGuide},
		{[]string{"skills", "get", "read"}, readGuide},
	} {
		var out bytes.Buffer
		if err := newRoot(tc.args, &out, closedProfile(t)).ExecuteContext(t.Context()); err != nil || out.Len() == 0 || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v: %v, %q", tc.args, err, out.String())
		}
	}
	checkUsage(t, "skills", "get")
	checkUsage(t, "skills", "get", "read", "extra")
}
