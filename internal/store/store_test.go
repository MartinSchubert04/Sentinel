package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigrateSizes(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var av int
	db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av)
	if av != 2 {
		t.Errorf("auto_vacuum = %d, quería 2 (incremental)", av)
	}
	var jm string
	db.QueryRow(`PRAGMA journal_mode`).Scan(&jm)
	if jm != "wal" {
		t.Errorf("journal_mode = %s", jm)
	}
	steps := []string{
		`CREATE TABLE test_a (k INTEGER PRIMARY KEY, v TEXT)`,
		`CREATE INDEX test_a_v ON test_a(v)`,
	}
	for range 2 { // la segunda vez no hace nada
		if err := Migrate(db, "test", steps); err != nil {
			t.Fatal(err)
		}
	}
	var v int
	db.QueryRow(`SELECT version FROM schema_versions WHERE module='test'`).Scan(&v)
	if v != 2 {
		t.Fatalf("versión %d", v)
	}
	for i := range 2000 {
		db.Exec(`INSERT INTO test_a(v) VALUES(?)`, i)
	}
	ctx := context.Background()
	var x int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM dbstat LIMIT 1`).Scan(&x); err != nil {
		t.Logf("dbstat no disponible, se estima: %v", err)
	} else {
		t.Log("dbstat disponible")
	}
	if n := PrefixSize(ctx, db, "test_"); n <= 0 {
		t.Errorf("PrefixSize = %d", n)
	}
}
