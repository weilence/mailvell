package app

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/weilence/mailvell/internal/mail"
)

func TestAttachmentZIP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "附件.zip")
	files := []mail.Attachment{{Name: "../工作.txt", Data: []byte("一")}, {Name: "..\\工作.TXT", Data: []byte("二")}, {Name: "..", Data: []byte("三")}}
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := writeAttachmentZIP(ctx, path, files); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatal(err, string(data))
	}
	if err := writeAttachmentZIP(t.Context(), path, files); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 {
		t.Fatal(len(z.File))
	}
	for i, want := range []string{"工作.txt", "工作 (2).TXT", "attachment.bin"} {
		f := z.File[i]
		if f.Name != want {
			t.Fatal(f.Name)
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(data) != string(files[i].Data) {
			t.Fatal(err, string(data))
		}
	}
}
