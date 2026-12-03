package store

import (
	"context"
	"database/sql"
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

// 0004: as rutas dos recursos pasan de /srv/sftpgo/data a /srv/syncply/data
// (só as que están baixo esa raíz) e sae o informe da importación.
func TestMigrationDataDir(t *testing.T) {
	ctx := context.Background()
	sdb, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	db := &DB{sdb}
	defer db.Close()
	base, _ := listMigrations(migrationsFS)
	fsys := fstest.MapFS{}
	for _, m := range base[:3] {
		b, _ := migrationsFS.ReadFile("migrations/" + m.name)
		fsys["migrations/"+m.name] = &fstest.MapFile{Data: b}
	}
	if err := db.migrate(ctx, fsys); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"/srv/sftpgo/data":                "/srv/syncply/data",
		"/srv/sftpgo/data/grupos/comun":   "/srv/syncply/data/grupos/comun",
		"/srv/sftpgo/data/usuarios/alice": "/srv/syncply/data/usuarios/alice",
		"/srv/sftpgo/database/x":          "/srv/sftpgo/database/x",
		"/outro/srv/sftpgo/data/x":        "/outro/srv/sftpgo/data/x",
	}
	i := 0
	for p := range paths {
		i++
		if _, err := db.ExecContext(ctx, `INSERT INTO resources (kind, name, path, syncthing_id, created_at)
			VALUES ('shared', ?, ?, ?, 0)`, fmt.Sprint("r", i), p, fmt.Sprint("id", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('sftpgo_import', '{}')`); err != nil {
		t.Fatal(err)
	}
	if err := db.migrate(ctx, migrationsFS); err != nil {
		t.Fatal(err)
	}
	for old, want := range paths {
		var got string
		if err := db.QueryRowContext(ctx, `SELECT path FROM resources WHERE syncthing_id = (SELECT syncthing_id FROM resources WHERE path = ?)`, want).Scan(&got); err != nil {
			t.Errorf("%s: non hai %s: %v", old, want, err)
		}
	}
	var n int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key = 'sftpgo_import'`).Scan(&n)
	if n != 0 {
		t.Error("segue o informe da importación")
	}
}
