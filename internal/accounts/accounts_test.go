package accounts

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/store"
)

type env struct {
	s       *Service
	db      *store.DB
	clock   time.Time
	changes int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "syncply.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(db.DB, Options{GroupsDir: "/srv/datos/grupos"})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{s: s, db: db, clock: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
	s.now = func() time.Time { return e.clock }
	s.logf = t.Logf
	s.OnChange(func() { e.changes++ })
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func (e *env) snap(t *testing.T) *pairing.Snapshot {
	t.Helper()
	s, err := e.s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	return s
}

// folders devolve usuario → etiquetas dos seus recursos.
func folders(s *pairing.Snapshot) map[string][]string {
	label := map[string]string{}
	for _, f := range s.Folders {
		label[f.ID] = f.Label
	}
	out := map[string][]string{}
	for _, u := range s.Users {
		out[u.Name] = []string{}
		for _, id := range u.Folders {
			out[u.Name] = append(out[u.Name], label[id])
		}
	}
	return out
}

func TestNewValidatesGroupsDir(t *testing.T) {
	for _, d := range []string{"", "rel", "/", "/a/../b", "/a/"} {
		if _, err := New(nil, Options{GroupsDir: d}); err == nil {
			t.Errorf("aceptou %q", d)
		}
	}
}

func TestGroupsAndUsers(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	s := e.s
	if err := s.CreateGroup(ctx, "equipo", "O equipo"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateGroup(ctx, "contas", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateGroup(ctx, "equipo", ""); !errors.Is(err, pairing.ErrExists) {
		t.Fatalf("grupo repetido: %v", err)
	}
	for _, bad := range []string{"", "a b", "../x", ".x", strings.Repeat("a", 65)} {
		if err := s.CreateGroup(ctx, bad, ""); !errors.Is(err, pairing.ErrBadRequest) {
			t.Errorf("grupo %q: %v", bad, err)
		}
	}
	if err := s.CreateUser(ctx, "alice", "contrasinal-a", []string{"equipo", "contas", "equipo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, "bob", "contrasinal-b", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, "alice", "x", nil); !errors.Is(err, pairing.ErrBadRequest) {
		t.Fatalf("usuario repetido: %v", err)
	}
	if err := s.CreateUser(ctx, "carol", "x", []string{"non-existe"}); !errors.Is(err, pairing.ErrBadRequest) {
		t.Fatalf("grupo inexistente: %v", err)
	}
	if e.changes != 4 {
		t.Fatalf("%d avisos de cambio", e.changes)
	}

	snap := e.snap(t)
	if got := folders(snap); !reflect.DeepEqual(got, map[string][]string{"alice": {"contas", "equipo"}, "bob": {}}) &&
		!reflect.DeepEqual(got, map[string][]string{"alice": {"equipo", "contas"}, "bob": {}}) {
		t.Fatalf("instantánea: %v", got)
	}
	for _, f := range snap.Folders {
		if !strings.HasPrefix(f.ID, "syncply-") || f.Path != "/srv/datos/grupos/"+f.Label {
			t.Errorf("recurso: %+v", f)
		}
	}

	users, _ := s.Users(ctx)
	if len(users) != 2 || users[0].Name != "alice" || !reflect.DeepEqual(users[0].Groups, []string{"contas", "equipo"}) ||
		!users[0].Enabled || users[1].Groups != nil {
		t.Fatalf("usuarios: %+v", users)
	}
	groups, _ := s.Groups(ctx)
	if len(groups) != 2 || groups[1].Name != "equipo" || !groups[1].Managed || groups[1].Description != "O equipo" ||
		!reflect.DeepEqual(groups[1].Members, []string{"alice"}) ||
		!reflect.DeepEqual(groups[1].Folders, []pairing.AdminFolder{{Name: "equipo", VirtualPath: "/equipo", Path: "/srv/datos/grupos/equipo"}}) {
		t.Fatalf("grupos: %+v", groups)
	}

	// Cambiar grupos.
	if err := s.SetGroups(ctx, "bob", []string{"equipo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGroups(ctx, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if got := folders(e.snap(t)); !reflect.DeepEqual(got, map[string][]string{"alice": {}, "bob": {"equipo"}}) {
		t.Fatalf("tras SetGroups: %v", got)
	}
	if err := s.SetGroups(ctx, "non-existe", nil); !errors.Is(err, pairing.ErrNoSuch) {
		t.Fatalf("SetGroups dun usuario inexistente: %v", err)
	}

	// Borrar grupos.
	if err := s.DeleteGroup(ctx, "equipo"); !errors.Is(err, pairing.ErrGroupInUse) {
		t.Fatalf("grupo con membros: %v", err)
	}
	if err := s.DeleteGroup(ctx, "contas"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, "contas"); !errors.Is(err, pairing.ErrNoSuch) {
		t.Fatalf("grupo xa borrado: %v", err)
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM resources WHERE name = 'contas'`).Scan(&n)
	if n != 0 {
		t.Fatal("o recurso do grupo borrado segue")
	}
	// Volver crealo dá un recurso novo (outro ID de Syncthing).
	if err := s.CreateGroup(ctx, "contas", ""); err != nil {
		t.Fatal(err)
	}

	// Borrar usuarios.
	if err := s.DeleteUser(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ctx, "bob"); !errors.Is(err, pairing.ErrNoSuch) {
		t.Fatalf("usuario xa borrado: %v", err)
	}
	e.db.QueryRow(`SELECT COUNT(*) FROM group_members`).Scan(&n)
	if n != 0 {
		t.Fatal("quedaron membresías dun usuario borrado")
	}
	if err := s.DeleteGroup(ctx, "equipo"); err != nil {
		t.Fatalf("grupo sen membros tras borrar o usuario: %v", err)
	}
}

// Recursos que non creou o panel (os importados de SFTPGo): persoais, grupos
// con varios recursos, permisos de só lectura.
func TestImportedShapes(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	s := e.s
	s.CreateUser(ctx, "alice", "contrasinal-a", nil)
	s.CreateUser(ctx, "bob", "contrasinal-b", nil)
	e.exec(t, `INSERT INTO resources (id, kind, name, path, syncthing_id, created_at) VALUES
		(10, 'home', 'alice', '/srv/datos/alice', 'sftpgo-home-alice', 0),
		(11, 'shared', 'comun', '/srv/datos/comun', 'sftpgo-folder-comun', 0),
		(12, 'shared', 'arquivo', '/srv/datos/arquivo', 'sftpgo-folder-arquivo', 0)`)
	e.exec(t, `INSERT INTO groups (id, name, created_at) VALUES (20, 'todos', 0)`)
	e.exec(t, `INSERT INTO group_members (group_id, user_id) SELECT 20, id FROM users`)
	e.exec(t, `INSERT INTO grants VALUES
		(10, 'user', (SELECT id FROM users WHERE name = 'alice'), 'write'),
		(11, 'group', 20, 'write'),
		(11, 'user', (SELECT id FROM users WHERE name = 'alice'), 'write'),
		(12, 'group', 20, 'read')`)

	got := folders(e.snap(t))
	if !reflect.DeepEqual(got, map[string][]string{"alice": {"comun", "alice (persoal)"}, "bob": {"comun"}}) {
		t.Fatalf("instantánea: %v", got)
	}
	groups, _ := s.Groups(ctx)
	if len(groups) != 1 || groups[0].Managed || len(groups[0].Folders) != 2 {
		t.Fatalf("grupo importado: %+v", groups)
	}
	if err := s.DeleteGroup(ctx, "todos"); !errors.Is(err, pairing.ErrBadRequest) {
		t.Fatalf("borrou un grupo que non é do panel: %v", err)
	}

	// Os usuarios desactivados, caducados ou sen web non sincronizan.
	e.exec(t, `UPDATE users SET disabled = 1 WHERE name = 'bob'`)
	if got := folders(e.snap(t)); got["bob"] != nil {
		t.Fatal("bob desactivado aparece")
	}
	e.exec(t, `UPDATE users SET disabled = 0, web_allowed = 0 WHERE name = 'bob'`)
	if got := folders(e.snap(t)); got["bob"] != nil {
		t.Fatal("bob sen web aparece")
	}
	e.exec(t, `UPDATE users SET web_allowed = 1, expires_at = ? WHERE name = 'bob'`, e.clock.Add(time.Hour).UnixMilli())
	if got := folders(e.snap(t)); got["bob"] == nil {
		t.Fatal("bob aínda non caducou")
	}
	e.clock = e.clock.Add(2 * time.Hour)
	if got := folders(e.snap(t)); got["bob"] != nil {
		t.Fatal("bob caducado aparece")
	}

	// Borrar a alice borra o seu persoal pero non o compartido.
	if err := s.DeleteUser(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	var names []string
	rows, _ := e.db.Query(`SELECT name FROM resources ORDER BY name`)
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	if !reflect.DeepEqual(names, []string{"arquivo", "comun"}) {
		t.Fatalf("recursos tras borrar a alice: %v", names)
	}
	var grants int
	e.db.QueryRow(`SELECT COUNT(*) FROM grants WHERE subject_type = 'user'`).Scan(&grants)
	if grants != 0 {
		t.Fatal("quedaron permisos dun usuario borrado")
	}
}

func TestCheckPassword(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	s := e.s
	s.CreateUser(ctx, "alice", "contrasinal-a", nil)
	if err := s.CheckPassword(ctx, "alice", "contrasinal-a", ""); err != nil {
		t.Fatal(err)
	}
	var last int64
	e.db.QueryRow(`SELECT last_login FROM users WHERE name = 'alice'`).Scan(&last)
	if last != e.clock.UnixMilli() {
		t.Fatalf("last_login %d", last)
	}
	users, _ := s.Users(ctx)
	if !users[0].LastLogin.Equal(e.clock) {
		t.Fatalf("LastLogin %v", users[0].LastLogin)
	}
	for _, c := range [][2]string{{"alice", "mal"}, {"ninguén", "contrasinal-a"}, {"alice", ""}} {
		if err := s.CheckPassword(ctx, c[0], c[1], ""); !errors.Is(err, pairing.ErrBadLogin) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if err := s.SetPassword(ctx, "alice", "outro-contrasinal"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckPassword(ctx, "alice", "contrasinal-a", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal("o contrasinal vello segue valendo")
	}
	if err := s.SetPassword(ctx, "ninguén", "x"); !errors.Is(err, pairing.ErrNoSuch) {
		t.Fatalf("SetPassword dun usuario inexistente: %v", err)
	}
	e.exec(t, `UPDATE users SET disabled = 1`)
	if err := s.CheckPassword(ctx, "alice", "outro-contrasinal", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal("entrou un usuario desactivado")
	}

	// Un hash de SFTPGo (bcrypt) vale e pásase a argon2id ao entrar.
	bc := "$2a$04$" // custo mínimo para que a proba sexa rápida
	h, _ := hashBcrypt("de-sftpgo")
	if !strings.HasPrefix(h, bc) {
		t.Fatal(h)
	}
	e.exec(t, `INSERT INTO users (name, password_hash, created_at) VALUES ('vello', ?, 0)`, h)
	if err := s.CheckPassword(ctx, "vello", "de-sftpgo", ""); err != nil {
		t.Fatal(err)
	}
	var nh string
	e.db.QueryRow(`SELECT password_hash FROM users WHERE name = 'vello'`).Scan(&nh)
	if !strings.HasPrefix(nh, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("non se rehasheou: %s", nh)
	}
	if err := s.CheckPassword(ctx, "vello", "de-sftpgo", ""); err != nil {
		t.Fatal("non entra tras o rehash")
	}

	// Sen hash ou con hash descoñecido non se entra.
	e.exec(t, `INSERT INTO users (name, password_hash, created_at) VALUES ('sen', '', 0), ('raro', '$md5$x', 0)`)
	for _, u := range []string{"sen", "raro"} {
		if err := s.CheckPassword(ctx, u, "", ""); !errors.Is(err, pairing.ErrBadLogin) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestAdmins(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	s := e.s
	b := s.AdminBackend()
	if _, err := b.Login(ctx, "admin", "x", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal(err)
	}
	if ok, err := s.EnsureAdmin(ctx, "admin", "primeiro"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.EnsureAdmin(ctx, "outro", "segundo"); ok || err != nil {
		t.Fatal("creou un segundo administrador", ok, err)
	}
	sess, err := b.Login(ctx, "admin", "primeiro", "")
	if err != nil {
		t.Fatal(err)
	}
	if !sess.Expires().IsZero() {
		t.Fatal("a sesión ten caducidade")
	}
	if err := sess.CreateGroup(ctx, "equipo", ""); err != nil {
		t.Fatal(err)
	}
	// Un usuario non é administrador (e viceversa).
	s.CreateUser(ctx, "alice", "contrasinal-a", nil)
	if _, err := b.Login(ctx, "alice", "contrasinal-a", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal("un usuario entrou no panel")
	}
	if err := s.CheckPassword(ctx, "admin", "primeiro", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal("o administrador entrou como usuario")
	}
	if err := s.SetAdminPassword(ctx, "admin", "cambiado"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Login(ctx, "admin", "primeiro", ""); !errors.Is(err, pairing.ErrBadLogin) {
		t.Fatal("o contrasinal vello do admin segue valendo")
	}
	if err := s.SetAdminPassword(ctx, "dous", "novo"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Login(ctx, "dous", "novo", ""); err != nil {
		t.Fatal(err)
	}
}

func TestMovedDataPath(t *testing.T) {
	for in, want := range map[string]string{
		"/srv/sftpgo/data":         "/srv/syncply/data",
		"/srv/sftpgo/data/grupos":  "/srv/syncply/data/grupos",
		"/srv/sftpgo/database":     "/srv/sftpgo/database",
		"/srv/syncply/data/grupos": "/srv/syncply/data/grupos",
		"/datos/grupos":            "/datos/grupos",
	} {
		if got := MovedDataPath(in); got != want {
			t.Errorf("%s → %s, esperábase %s", in, got, want)
		}
	}
}
