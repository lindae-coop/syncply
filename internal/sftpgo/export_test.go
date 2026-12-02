package sftpgo

import (
	"context"
	"database/sql"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/store"
)

// Columnas e táboas que só usa a exportación, sobre testSchema.
const exportSchema = `
ALTER TABLE users ADD COLUMN password text NULL;
ALTER TABLE users ADD COLUMN description varchar(512) NULL;
ALTER TABLE users ADD COLUMN created_at bigint NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN last_login bigint NOT NULL DEFAULT 0;
ALTER TABLE groups ADD COLUMN description varchar(512) NULL;
CREATE TABLE "admins" ("id" integer PRIMARY KEY, "username" varchar(255) NOT NULL UNIQUE, "password" varchar(255) NOT NULL,
  "status" integer NOT NULL, "permissions" text NOT NULL, "role_id" integer NULL);

-- Máis casos: grupo cun membro que ten menos permisos (persoal restrinxido
-- en /proxecto), grupo sen membros, cartafol dun usuario, rutas con
-- %username%, cartafoles de só lectura, pertenza.
INSERT INTO folders VALUES (3, 'proxecto', '/srv/proxecto', '{"provider":0}'), (4, 'baleiro', '/srv/baleiro', NULL),
  (5, 'privado', '/srv/privado', '{"provider":0}'), (6, 'porusuario', '/srv/pu/%username%', '{"provider":0}'),
  (7, 'lectura', '/srv/lectura', '{"provider":0}');
INSERT INTO groups VALUES (3, 'proxecto', '{"permissions":{"/proxecto":["*"],"/lectura":["list","download"]}}', 'O proxecto'),
  (4, 'sen-membros', '{"permissions":{"/baleiro":["*"]}}', NULL),
  (5, 'plantilla', '{"permissions":{"/pu":["*"]}}', NULL),
  (6, 'pertenza', '{"permissions":{"/comun":["*"]}}', NULL);
INSERT INTO groups_folders_mapping VALUES (3, 3, 3, '/proxecto', 0), (4, 4, 4, '/baleiro', 0), (5, 6, 5, '/pu', 0),
  (6, 7, 3, '/lectura', 0), (7, 1, 6, '/comun', 0);
INSERT INTO users (id, username, status, expiration_date, home_dir, permissions, filters, filesystem, deleted_at, password, last_login) VALUES
  (11, 'xan', 1, 0, '/srv/xan', '{"/":["*"]}', NULL, NULL, 0, '$2a$04$PLACEHOLDER', 1700000000000),
  (12, 'eva', 1, 0, '/srv/eva', '{"/":["*"],"/proxecto":["list","download"]}', NULL, NULL, 0, NULL, 0),
  (13, 'ana', 1, 0, '/srv/ana', '{"/":["list"]}', NULL, NULL, 0, '$pbkdf2-sha256$x', 0);
INSERT INTO users_folders_mapping VALUES (1, 11, 5, '/privado', 0);
INSERT INTO users_groups_mapping VALUES (4, 11, 3, 2, 0), (5, 12, 3, 2, 0), (6, 11, 5, 2, 0), (7, 12, 5, 2, 0),
  (8, 13, 6, 3, 0), (9, 13, 1, 2, 0);
INSERT INTO admins VALUES (1, 'admin', '$2a$04$PLACEHOLDER', 1, '["*"]', NULL),
  (2, 'limitado', 'x', 1, '["add_users"]', NULL), (3, 'conrol', 'x', 1, '["*"]', 1), (4, 'apagado', 'x', 0, '["*"]', NULL);
`

func openFixture(t *testing.T) (*Directory, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sftpgo.db")
	w, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("contrasinal-xan"), bcrypt.MinCost)
	if _, err := w.Exec(testSchema + strings.ReplaceAll(exportSchema, "$2a$04$PLACEHOLDER", string(hash))); err != nil {
		t.Fatal(err)
	}
	d, err := Open(Config{DB: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	d.logf = t.Logf
	return d, string(hash)
}

// view: usuario → "id=ruta" dos recursos que se lle ofrecen.
func view(s *pairing.Snapshot) map[string][]string {
	path := map[string]string{}
	for _, f := range s.Folders {
		path[f.ID] = f.Path
	}
	out := map[string][]string{}
	for _, u := range s.Users {
		out[u.Name] = []string{}
		for _, id := range u.Folders {
			out[u.Name] = append(out[u.Name], id+"="+path[id])
		}
		slices.Sort(out[u.Name])
	}
	return out
}

func TestExportImportSameSnapshot(t *testing.T) {
	ctx := context.Background()
	d, _ := openFixture(t)
	before, err := d.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	data, err := d.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "syncply.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, err := accounts.New(db.DB, accounts.Options{GroupsDir: "/srv/grupos"})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := acc.Import(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	after, err := acc.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	vb, va := view(before), view(after)
	if !maps.EqualFunc(vb, va, slices.Equal) {
		t.Fatalf("instantáneas distintas:\nSFTPGo:   %v\nSyncply:  %v", vb, va)
	}
	if len(va) == 0 || len(va["xan"]) == 0 {
		t.Fatalf("a proba non cobre nada: %v", va)
	}
	for _, f := range after.Folders {
		if !strings.HasPrefix(f.ID, "sftpgo-") {
			t.Errorf("ID cambiado: %s", f.ID)
		}
	}
	t.Logf("instantánea: %v", va)
	for _, r := range rec.Report {
		t.Logf("informe: %s", r)
	}

	// Grupos: proxecto non se pode conceder ao grupo (eva ten menos permisos);
	// sen-membros si (decídese polo propio grupo).
	groups, _ := acc.Groups(ctx)
	byName := map[string]pairing.AdminGroup{}
	for _, g := range groups {
		byName[g.Name] = g
	}
	if _, ok := byName[SyncthingGroup]; ok {
		t.Error("importouse o grupo técnico syncthing")
	}
	if g := byName["proxecto"]; len(g.Folders) != 0 || g.Description != "O proxecto" {
		t.Errorf("proxecto: %+v", g)
	}
	if g := byName["sen-membros"]; len(g.Folders) != 1 || g.Folders[0].Name != "baleiro" {
		t.Errorf("sen-membros: %+v", g)
	}
	if g := byName["equipo"]; len(g.Folders) != 1 || g.Folders[0].Name != "comun" {
		t.Errorf("equipo: %+v", g)
	}
	users, _ := acc.Users(ctx)
	for _, u := range users {
		if u.Name == "ana" && !slices.Equal(u.Groups, []string{"equipo"}) {
			t.Errorf("grupos de ana (o de pertenza non se importa): %v", u.Groups)
		}
	}

	want := []string{
		"grupo proxecto: o cartafol proxecto non se ofrecía a todos os membros",
		"usuario ana: contrasinal en formato non soportado",
		"usuario eva: sen contrasinal en SFTPGo",
		"usuario senhttp: non podía entrar no WebClient",
		"usuario xan: o cartafol lectura (/lectura) non se ofrecía (sen permiso de escritura completo)",
		"usuario proba: o cartafol nube (/nube) non se ofrecía (almacenamento non local ou cifrado)",
		"administrador limitado: con rol ou permisos limitados",
		"administrador conrol: con rol ou permisos limitados",
		"administrador apagado: desactivado",
	}
	for _, w := range want {
		if !slices.ContainsFunc(rec.Report, func(r string) bool { return strings.HasPrefix(r, w) }) {
			t.Errorf("falta no informe: %q", w)
		}
	}
	if rec.Admins != 1 {
		t.Errorf("%d administradores importados", rec.Admins)
	}

	// Contrasinais: o bcrypt de SFTPGo vale; o administrador tamén.
	if err := acc.CheckPassword(ctx, "xan", "contrasinal-xan", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := acc.AdminBackend().Login(ctx, "admin", "contrasinal-xan", ""); err != nil {
		t.Fatal(err)
	}
	// Desactivados, caducados e sen web impórtanse pero non entran.
	for _, u := range []string{"desactivado", "caducado", "senhttp"} {
		if !slices.ContainsFunc(users, func(a pairing.AdminUser) bool { return a.Name == u }) {
			t.Errorf("non se importou %s", u)
		}
	}
	if slices.ContainsFunc(users, func(a pairing.AdminUser) bool { return a.Name == "borrado" }) {
		t.Error("importouse un usuario borrado")
	}

	// Só unha vez.
	if _, err := acc.Import(ctx, data); err == nil {
		t.Fatal("importou dúas veces")
	}
	got, err := acc.Imported(ctx, "sftpgo")
	if err != nil || got == nil || got.Users != len(data.Users) {
		t.Fatalf("marca: %+v %v", got, err)
	}
}

func TestImportRefusesNonEmpty(t *testing.T) {
	ctx := context.Background()
	d, _ := openFixture(t)
	data, err := d.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	db, _ := store.Open(ctx, filepath.Join(t.TempDir(), "syncply.db"))
	defer db.Close()
	acc, _ := accounts.New(db.DB, accounts.Options{GroupsDir: "/srv/grupos"})
	if err := acc.CreateGroup(ctx, "xa", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := acc.Import(ctx, data); err != accounts.ErrNotEmpty {
		t.Fatalf("importou nunha BD con contas: %v", err)
	}
}
