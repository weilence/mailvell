package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestFileSecrets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plain-v1")
	file := filepath.Join(dir, CredentialsFile)
	s := NewFileSecrets(dir)
	for _, invalid := range []string{"env:", "env:HOME", "env:MAILVELL_SECRET_!", "env:MAILVELL_SECRET_"} {
		if s.SetPassword("imap:in", invalid) == nil {
			t.Fatal("invalid reference accepted")
		}
	}
	if s.SetPassword("oauth:test", "env:MAILVELL_SECRET_TEST") == nil {
		t.Fatal("token accepted password input")
	}
	if err := s.Set("oauth:test", "env:literal"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			if e := s.SetPassword(fmt.Sprintf("smtp:%d", i), "synthetic"); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	s = NewFileSecrets(dir)
	for i := range 10 {
		key := fmt.Sprintf("smtp:%d", i)
		if v, e := s.Get(key); e != nil || v != "synthetic" {
			t.Fatal("lost update", e)
		}
		if e := s.Delete(key); e != nil {
			t.Fatal(e)
		}
		if _, e := s.Get(key); e == nil {
			t.Fatal("not deleted")
		}
	}
	if v, e := s.Get("oauth:test"); e != nil || v != "env:literal" {
		t.Fatal("token interpreted", e)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{dir, file} {
			info, e := os.Stat(path)
			if e != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatal("unexpected permissions", e)
			}
		}
	}
	for _, bad := range []string{`{"oauth:test":{"env":"MAILVELL_SECRET_TEST"}}`, `{"imap:test":{"env":"MAILVELL_SECRET_TEST","value":"fallback"}}`, `null`, `{} {}`} {
		if e := os.WriteFile(file, []byte(bad), 0600); e != nil {
			t.Fatal(e)
		}
		if s.Set("smtp:test", "test") == nil {
			t.Fatal("invalid data accepted")
		}
		if b, e := os.ReadFile(file); e != nil || string(b) != bad {
			t.Fatal("corrupt data overwritten")
		}
	}
}
