package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCommandErrorsArePrivate(t *testing.T) {
	for _, args := range [][]string{
		{"mail", "send", "private", "--json"},
		{"mail", "search", "private", "--remote", "--json"},
		{"mail", "search", "--json", "--limit", "private"},
		{"mail", "read", "private", "--json=true"},
		{"skills", "get", "private", "--json"},
		{"private", "--json"},
	} {
		var out, stderr bytes.Buffer
		code := Run(t.Context(), args, &out, &stderr)
		var response struct {
			Error problem `json:"error"`
		}
		if code != 1 || out.Len() != 0 || json.Unmarshal(stderr.Bytes(), &response) != nil || response.Error.Code != "invalid_arguments" || strings.Contains(stderr.String(), "private") {
			t.Errorf("%v: exit %d stdout=%q stderr=%q", args, code, out.String(), stderr.String())
		}
	}
}
