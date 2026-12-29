package app

import (
	"os"
	"path/filepath"
	"testing"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

func TestWriteAttachment(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"report.txt", "../report.txt", "..\\report.txt", "..", "bad:name"} {
		if err := writeAttachment(dir, mc.Attachment{Name: name, Data: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"report.txt", "report (2).txt", "report (3).txt", "attachment.bin", "attachment (2).bin"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(data) != 1 || data[0] != byte(i) {
			t.Fatal(name, data, err)
		}
	}
}
