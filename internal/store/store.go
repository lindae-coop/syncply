// Package store abre a base de datos SQLite de pairsrv e aplica as súas
// migracións.
//
// Cada cambio de esquema é un ficheiro novo en migrations/, co nome
// NNNN_descricion.sql (NNNN consecutivo desde 0001). Os ficheiros xa
// publicados nunca se modifican: as instalacións existentes só aplican os que
// lles faltan, na orde do número, dentro dunha transacción cada un.
//
// Este paquete non coñece o dominio: as táboas úsanas os outros paquetes
// (pairing, accounts...).
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type DB struct {
	*sql.DB
}

// Open abre (ou crea) a BD en path e aplica as migracións pendentes.
func Open(ctx context.Context, path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// SQLite crea os ficheiros -wal e -shm cos permisos da BD: creala xa
	// con 0600 (conteñen segredos).
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Un só proceso escribe: unha conexión evita erros SQLITE_BUSY entre
	// conexións do propio pool.
	sdb.SetMaxOpenConns(1)
	db := &DB{sdb}
	if err := db.migrate(ctx, migrationsFS); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			sdb.Close()
			return nil, err
		}
	}
	return db, nil
}

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version int
	name    string
}

func listMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, err
	}
	var ms []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migración con nome non válido: %s", e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		ms = append(ms, migration{v, e.Name()})
	}
	slices.SortFunc(ms, func(a, b migration) int { return a.version - b.version })
	for i, m := range ms {
		if m.version != i+1 {
			return nil, fmt.Errorf("migracións non consecutivas: falta a %04d", i+1)
		}
	}
	return ms, nil
}

// Version devolve a versión do esquema aplicada (0 nunha BD nova).
func (db *DB) Version(ctx context.Context) (int, error) {
	var v int
	err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	return v, err
}

func (db *DB) migrate(ctx context.Context, fsys fs.FS) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
	)`); err != nil {
		return err
	}
	ms, err := listMigrations(fsys)
	if err != nil {
		return err
	}
	cur, err := db.Version(ctx)
	if err != nil {
		return err
	}
	if cur > len(ms) {
		// BD dunha versión de pairsrv máis nova: non se pode volver atrás.
		return fmt.Errorf("esquema v%d máis novo ca este pairsrv (v%d)", cur, len(ms))
	}
	for _, m := range ms[cur:] {
		body, err := fs.ReadFile(fsys, "migrations/"+m.name)
		if err != nil {
			return err
		}
		if err := db.Tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, m.version)
			return err
		}); err != nil {
			return fmt.Errorf("migración %s: %w", m.name, err)
		}
	}
	return nil
}

// Tx executa f nunha transacción: confirma se f non devolve erro e desfai
// en caso contrario.
func (db *DB) Tx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
