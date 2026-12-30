package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/vault"
)

func TestExistingReadOnly(t *testing.T) {
	for _, keys := range []*vault.Keys{vault.Plain(), testutil.Keys} {
		dir := t.TempDir()
		if c, err := OpenExisting(dir, keys, true); err == nil {
			c.Close()
			t.Fatal("opened nonexistent DB")
		}
		if _, err := os.Stat(filepath.Join(dir, "mail.db")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("created database")
		}
		db, err := Open(dir, keys)
		if err != nil {
			t.Fatal(err)
		}
		draft, err := db.SaveDraft(t.Context(), Draft{AccountID: "a", Body: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		for _, running := range []bool{true, false} {
			if !running {
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			ro, err := OpenExisting(dir, keys, true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ro.Draft(t.Context(), draft.ID)
			if err != nil || got.Body != "fixture" {
				t.Fatal("read", err)
			}
			if _, err = ro.SaveDraft(t.Context(), Draft{AccountID: "a", Body: "blocked"}); err == nil {
				t.Fatal("write succeeded")
			}
			if err = ro.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
