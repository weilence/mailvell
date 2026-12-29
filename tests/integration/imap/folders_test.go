package imap_test

import (
	"github.com/weilence/mailvell/internal/mailcache"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"testing"
)

func TestFolderHierarchySurvivesCacheRestart(t *testing.T) {
	srv, c, ac := mockIMAP(t, imapmock.Options{ListDelimiters: map[string]string{"Work.News": ".", "Flat/Name": ""}})
	for _, path := range []string{"Work.News", "Flat/Name", "Work/Other"} {
		srv.CreateFolder(path)
	}
	fs, err := c.Folders(t.Context(), ac)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cache, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = cache.SaveFolders(t.Context(), ac, fs)
	cache.Close()
	if err != nil {
		t.Fatal(err)
	}
	cache, err = mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	restored, err := cache.Folders(t.Context(), ac)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]mailcore.Folder{}
	for _, f := range restored {
		byID[f.Name] = f
	}
	if byID["Work.News"].ParentID != "Work" || byID["Work/Other"].ParentID != "Work" || byID["Work"].Selectable || byID["Work"].Name != "Work" || !byID["Flat/Name"].Selectable || byID["Flat/Name"].ParentID != "" {
		t.Fatal(restored)
	}
}
