package storage

import (
	"database/sql"
	"errors"
	"testing"
)

func TestRemoteImageEviction(t *testing.T) {
	db := openTest(t, t.TempDir())
	ctx := t.Context()
	for _, k := range []string{"old", "recent"} {
		must(t, db.WriteRemoteImage(ctx, "a", k, []byte("{}"), []byte("png"), db.ImageEpoch()))
	}
	_, err := db.db.Exec(`UPDATE remote_images SET touched=0`)
	must(t, err)
	_, err = db.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<4094)
 INSERT INTO remote_images(scope,id,meta,data,touched) SELECT 'b',cast(x as text),x'00',x'00',x FROM n`)
	must(t, err)
	_, _, err = db.ReadRemoteImage(ctx, "a", "recent")
	must(t, err)
	must(t, db.WriteRemoteImage(ctx, "a", "new", []byte("{}"), []byte("png"), db.ImageEpoch()))
	if _, _, err = db.ReadRemoteImage(ctx, "a", "old"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	_, _, err = db.ReadRemoteImage(ctx, "a", "recent")
	must(t, err)
}
