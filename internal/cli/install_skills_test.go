package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallSkillsPreservesCustomFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	checkUsage(t, "install-skills", "extra")
	for range 2 {
		var out bytes.Buffer
		if err := newRoot([]string{"install-skills", "--project"}, &out, closedProfile(t)).ExecuteContext(t.Context()); err != nil || out.Len() == 0 {
			t.Fatal(err, out.String())
		}
	}
	for _, dir := range []string{".agents", ".claude"} {
		data, err := os.ReadFile(filepath.Join(dir, "skills", "mailvell", "SKILL.md"))
		if err != nil || !bytes.Equal(data, skill) {
			t.Fatal(dir, err)
		}
	}
	path := filepath.Join(".agents", "skills", "mailvell", "SKILL.md")
	if err := os.WriteFile(path, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := install(".", "codex"); err == nil {
		t.Fatal("overwrote skill")
	}
	if b, _ := os.ReadFile(path); string(b) != "custom" {
		t.Fatal("lost user file")
	}
}
