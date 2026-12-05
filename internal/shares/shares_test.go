package shares

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/store"
)

type env struct {
	s   *Service
	acc *accounts.Service
	now time.Time
	res map[string]int64 // recurso por nome
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "syncply.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	acc, _ := accounts.New(db.DB, accounts.Options{GroupsDir: filepath.Join(dir, "grupos")})
	for _, g := range []string{"equipo", "outro"} {
		if err := acc.CreateGroup(ctx, g, ""); err != nil {
			t.Fatal(err)
		}
	}
	acc.CreateUser(ctx, "alice", "contrasinal-a", []string{"equipo"})
	acc.CreateUser(ctx, "bob", "contrasinal-b", []string{"equipo"})
	e := &env{s: New(db.DB, acc.UserResources), acc: acc, now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), res: map[string]int64{}}
	e.s.now = func() time.Time { return e.now }
	all, _ := acc.AllResources(ctx)
	for _, r := range all {
		e.res[r.Name] = r.ID
	}
	// alice só le "outro".
	if _, err := db.Exec(`INSERT INTO grants (resource_id, subject_type, subject_id, perm)
		SELECT r.id, 'user', u.id, 'read' FROM resources r, users u WHERE r.name = 'outro' AND u.name = 'alice'`); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestCreateResolve(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, n := range []NewShare{
		{ResourceID: e.res["equipo"], Days: 0},
		{ResourceID: e.res["equipo"], Days: 31},                  // máximo por defecto: 30
		{ResourceID: e.res["outro"], Days: 7},                    // só lectura
		{ResourceID: 999, Days: 7},                               // non existe
		{ResourceID: e.res["equipo"], Days: 7, Password: "abc"},  // contrasinal curto
		{ResourceID: e.res["equipo"], Days: 7, MaxDownloads: -1}, // descargas
	} {
		if _, err := e.s.Create(ctx, "alice", n); !errors.Is(err, ErrBad) {
			t.Errorf("%+v: %v", n, err)
		}
	}
	tok, err := e.s.Create(ctx, "alice", NewShare{ResourceID: e.res["equipo"], Path: "docs/a.txt", Days: 7})
	if err != nil || len(tok) != 22 {
		t.Fatal(tok, err)
	}
	sh, err := e.s.Resolve(ctx, tok)
	if err != nil || sh.Path != "docs/a.txt" || sh.Dir || sh.CreatedBy != "alice" || sh.Name() != "a.txt" ||
		sh.Resource.Path == "" || !sh.Resource.Write || sh.HasPassword || !sh.ExpiresAt.Equal(e.now.AddDate(0, 0, 7)) {
		t.Fatalf("%+v %v", sh, err)
	}
	for _, bad := range []string{"", tok[:21], tok + "x", "AAAAAAAAAAAAAAAAAAAAAA"} {
		if _, err := e.s.Resolve(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	// Caduca.
	e.now = e.now.AddDate(0, 0, 7)
	if _, err := e.s.Resolve(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("caducada: %v", err)
	}
	// O administrador amplía o máximo.
	if err := e.s.SetSettings(ctx, Settings{MaxDays: 90, MaxZipMB: 10}); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.s.Settings(ctx); st.MaxDays != 90 || st.MaxZipMB != 10 {
		t.Fatalf("%+v", st)
	}
	if _, err := e.s.Create(ctx, "alice", NewShare{ResourceID: e.res["equipo"], Days: 60}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetSettings(ctx, Settings{MaxDays: 0}); !errors.Is(err, ErrBad) {
		t.Fatal(err)
	}
}

func TestCreatorAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tok, _ := e.s.Create(ctx, "alice", NewShare{ResourceID: e.res["equipo"], Dir: true, Days: 7})
	if _, err := e.s.Resolve(ctx, tok); err != nil {
		t.Fatal(err)
	}
	e.acc.SetEnabled(ctx, "alice", false)
	if _, err := e.s.Resolve(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("desactivada: %v", err)
	}
	e.acc.SetEnabled(ctx, "alice", true)
	if _, err := e.s.Resolve(ctx, tok); err != nil {
		t.Fatalf("reactivada: %v", err)
	}
	e.acc.SetGroups(ctx, "alice", nil)
	if _, err := e.s.Resolve(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fóra do grupo: %v", err)
	}
	// Ao borrar o usuario, as súas ligazóns.
	e.acc.SetGroups(ctx, "alice", []string{"equipo"})
	e.acc.DeleteUser(ctx, "alice")
	if all, _ := e.s.All(ctx); len(all) != 0 {
		t.Fatalf("quedan %d", len(all))
	}
}

func TestDownloadsPasswordRevoke(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tok, _ := e.s.Create(ctx, "alice", NewShare{ResourceID: e.res["equipo"], Path: "x", Days: 7, MaxDownloads: 2, Password: "segredo"})
	sh, _ := e.s.Resolve(ctx, tok)
	if !sh.HasPassword || e.s.CheckPassword(sh, "mal") || !e.s.CheckPassword(sh, "segredo") {
		t.Fatal("contrasinal")
	}
	for i := range 2 {
		if err := e.s.Download(ctx, sh.ID); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := e.s.Download(ctx, sh.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("terceira: %v", err)
	}
	if _, err := e.s.Resolve(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Fatalf("esgotada: %v", err)
	}

	tok2, _ := e.s.Create(ctx, "alice", NewShare{ResourceID: e.res["equipo"], Path: "y", Days: 7})
	sh2, _ := e.s.Resolve(ctx, tok2)
	if err := e.s.Revoke(ctx, sh2.ID, "bob"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob revoga a de alice: %v", err)
	}
	if err := e.s.Revoke(ctx, sh2.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Resolve(ctx, tok2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revogada: %v", err)
	}
	tok3, _ := e.s.Create(ctx, "bob", NewShare{ResourceID: e.res["equipo"], Days: 30})
	sh3, _ := e.s.Resolve(ctx, tok3)
	if err := e.s.Revoke(ctx, sh3.ID, ""); err != nil { // administrador
		t.Fatal(err)
	}

	mine, _ := e.s.ByUser(ctx, "alice")
	if len(mine) != 2 || mine[0].Status(e.now) != "revogada" || mine[1].Status(e.now) != "esgotada" {
		t.Fatalf("de alice: %+v", mine)
	}
	if all, _ := e.s.All(ctx); len(all) != 3 {
		t.Fatalf("todas: %d", len(all))
	}
	// Limpeza: as revogadas e caducadas hai máis de 30 días.
	e.now = e.now.AddDate(0, 0, 31)
	if n, err := e.s.Purge(ctx, 30*24*time.Hour); err != nil || n != 2 {
		t.Fatalf("purga: %d %v", n, err)
	}
	if all, _ := e.s.All(ctx); len(all) != 1 { // a esgotada aínda non caducou hai 30 días
		t.Fatalf("despois da purga: %d", len(all))
	}
}
