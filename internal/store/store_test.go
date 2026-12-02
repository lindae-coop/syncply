package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestOpenMigratesAndReopens(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sub", "syncply.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := listMigrations(migrationsFS)
	v, err := db.Version(ctx)
	if err != nil || v != len(want) {
		t.Fatalf("versión %d (%v), esperaba %d", v, err, len(want))
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO managed_folders (id) VALUES ('x')`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", p, fi.Mode(), err)
		}
	}
	db.Close()

	// Reabrir non volve aplicar nada e conserva os datos.
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM managed_folders`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d filas", n)
	}
}

func TestMigrateIncremental(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base, _ := listMigrations(migrationsFS)
	fsys := fstest.MapFS{}
	for _, m := range base {
		b, _ := migrationsFS.ReadFile("migrations/" + m.name)
		fsys["migrations/"+m.name] = &fstest.MapFile{Data: b}
	}
	next := len(base) + 1
	fsys[filepathName(next, "proba")] = &fstest.MapFile{Data: []byte(`CREATE TABLE proba (x INTEGER);`)}
	if err := db.migrate(ctx, fsys); err != nil {
		t.Fatal(err)
	}
	if v, _ := db.Version(ctx); v != next {
		t.Fatalf("versión %d", v)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO proba VALUES (1)`); err != nil {
		t.Fatal(err)
	}

	// Unha migración que falla non deixa nada aplicado.
	fsys[filepathName(next+1, "mala")] = &fstest.MapFile{Data: []byte(`CREATE TABLE mala (x); SELECT * FROM non_existe;`)}
	if err := db.migrate(ctx, fsys); err == nil {
		t.Fatal("esperaba erro")
	}
	if v, _ := db.Version(ctx); v != next {
		t.Fatalf("versión %d tras fallo", v)
	}
	if _, err := db.ExecContext(ctx, `SELECT * FROM mala`); err == nil {
		t.Fatal("a táboa da migración fallida quedou creada")
	}
}

func TestNewerSchemaRejected(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (999)`)
	db.Close()
	if _, err := Open(ctx, path); err == nil {
		t.Fatal("abriu unha BD cun esquema máis novo")
	}
}

func TestBadMigrationNames(t *testing.T) {
	for _, fsys := range []fstest.MapFS{
		{"migrations/0001_a.sql": {}, "migrations/0003_c.sql": {}},
		{"migrations/1_a.sql": {}},
		{"migrations/0001_A.sql": {}},
	} {
		if _, err := listMigrations(fsys); err == nil {
			t.Errorf("aceptou %v", fsys)
		}
	}
}

func filepathName(v int, name string) string {
	return fmt.Sprintf("migrations/%04d_%s.sql", v, name)
}
