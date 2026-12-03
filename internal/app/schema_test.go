package app

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/micazi/tickify-os/internal/data/sqlite"
)

func TestFreshSchemaRejectsLegacyDatabaseWithoutAlteringIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tickify.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TABLE legacy_marker(value TEXT); INSERT INTO legacy_marker(value) VALUES('preserve until explicit reset')`); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if store, e := sqlite.Open(dir); e == nil {
		_ = store.Close()
		t.Fatal("legacy database accepted")
	} else if !strings.Contains(e.Error(), "reset") {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var marker string
	if e = db.QueryRow(`SELECT value FROM legacy_marker`).Scan(&marker); e != nil || marker != "preserve until explicit reset" {
		t.Fatal(marker, e)
	}
}
