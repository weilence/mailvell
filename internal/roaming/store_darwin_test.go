package roaming

import "testing"

// Exercise native symbol resolution and CF ownership without accessing a keychain.
func TestQueryDictionary(t *testing.T) {
	if err := query("synthetic", func(q ref) error {
		for _, key := range []string{"Class", "AttrAccount", "AttrService", "AttrSynchronizable"} {
			if lookup(q, symbols[key]) == 0 {
				t.Fatalf("missing %s", key)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
