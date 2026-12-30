package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestCommandHelp(t *testing.T) {
	source := closedProfile(t)
	for _, tc := range []struct {
		args       []string
		want, omit string
	}{
		{nil, "install-skills", "--limit"},
		{[]string{"--help"}, "install-skills", "--limit"},
		{[]string{"version"}, "mailvell 0.1.0", "用法"},
		{[]string{"mail"}, "search", "install-skills"},
		{[]string{"mail", "search", "--help"}, "--subject", "--offset"},
		{[]string{"help", "mail", "read"}, "--offset", "--subject"},
		{[]string{"folder", "list", "-h"}, "--account", "--limit"},
		{[]string{"install-skills", "--help"}, "--target", "--account"},
		{[]string{"--version"}, "mailvell 0.1.0", "用法"},
	} {
		var out bytes.Buffer
		if err := newRoot(tc.args, &out, source).ExecuteContext(t.Context()); err != nil || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.omit) {
			t.Errorf("%v: %v, %q", tc.args, err, out.String())
		}
	}
}

func TestUnknownCommandsAndExtraArgs(t *testing.T) {
	checkUsage(t, "version", "extra")
	checkUsage(t, "help", "mail", "unknown")
	checkUsage(t, "mail", "send")
}
