package sftpgo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
)

// Export traduce a BD de SFTPGo ao modelo de Syncply para importala
// (accounts.Import). Resultado: os mesmos usuarios e recursos que daría
// Snapshot, cos mesmos IDs de Syncthing, así que os equipos vinculados non
// notan o cambio. Regras:
//
//   - Recursos: só os que hoxe se ofrecen (persoal e cartafoles en disco
//     local con escritura completa). Os demais van ao informe.
//   - Un cartafol dun grupo concédese ao grupo só se se lles ofrecía a todos
//     os seus membros; se non, a cada usuario que o tiña (nunca se dá máis
//     acceso do que había).
//   - Pertenza: grupos primarios e secundarios, agás o técnico "syncthing".
//     Os de tipo pertenza non achegaban recursos e non se importan.
//   - Administradores: só os activos, sen rol e con todos os permisos.
func (d *Directory) Export(ctx context.Context) (*accounts.ImportData, error) {
	users, err := d.load(ctx)
	if err != nil {
		return nil, err
	}
	extra, err := d.userExtra(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := d.loadGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := &accounts.ImportData{Source: "sftpgo"}
	report := func(f string, a ...any) { out.Report = append(out.Report, fmt.Sprintf(f, a...)) }

	// Recursos ofrecidos a cada usuario, coa mesma resolución de conflitos
	// ca Snapshot (orde por nome; gaña a primeira ruta).
	res := map[string]accounts.ImportResource{}
	byPath := map[string]string{}
	offered := map[string]map[string]bool{} // usuario → IDs
	for _, u := range users {
		offered[u.Username] = map[string]bool{}
		got := map[string]bool{}
		for _, f := range resources(&u.rawUser) {
			got[f.ID] = true
			if prev, ok := res[f.ID]; ok {
				if prev.Path != f.Path {
					report("usuario %s: %s ten outra ruta (%s; xa importado con %s); non se lle ofrece", u.Username, f.ID, f.Path, prev.Path)
					continue
				}
			} else {
				if other, ok := byPath[f.Path]; ok {
					report("usuario %s: %s usa a mesma ruta ca %s (%s); non se importa", u.Username, f.ID, other, f.Path)
					continue
				}
				kind, name := "shared", strings.TrimPrefix(f.ID, "sftpgo-folder-")
				if strings.HasPrefix(f.ID, "sftpgo-home-") {
					kind, name = "home", u.Username
				}
				res[f.ID] = accounts.ImportResource{SyncthingID: f.ID, Kind: kind, Name: name, Path: f.Path}
				byPath[f.Path] = f.ID
			}
			offered[u.Username][f.ID] = true
		}
		// Cartafoles que o usuario ve en SFTPGo pero non se ofrecen.
		e := u.effective()
		for _, f := range e.Folders {
			if !got[folderID(f.Name)] {
				reason := "sen permiso de escritura completo"
				if f.Provider != localProvider {
					reason = "almacenamento non local ou cifrado"
				}
				report("usuario %s: o cartafol %s (%s) non se ofrecía (%s); non se importa", u.Username, f.Name, f.VirtualPath, reason)
			}
		}
	}

	// Grupos e a quen se concede cada recurso.
	members := map[string][]string{} // grupo → usuarios (primario/secundario)
	for _, u := range users {
		for _, g := range u.Groups {
			// load() xa descarta os grupos de tipo pertenza.
			if g.Name != SyncthingGroup {
				members[g.Name] = append(members[g.Name], u.Username)
			}
		}
	}
	viaGroup := map[string]map[string]bool{} // usuario → IDs cubertos por un grupo
	for _, g := range groups {
		if g.Name == SyncthingGroup {
			continue
		}
		ig := accounts.ImportGroup{Name: g.Name, Description: g.description}
		mem := members[g.Name]
		cand := g.candidates()
		for _, f := range g.Folders {
			id := folderID(f.Name)
			if _, ok := res[id]; !ok {
				// Non se ofrecía a ninguén. Nun grupo sen membros créase o
				// recurso se o grupo dese escritura.
				if len(mem) > 0 || !cand[id] {
					continue
				}
				if other, ok := byPath[f.Path]; ok {
					report("grupo %s: o cartafol %s usa a mesma ruta ca %s (%s); non se importa", g.Name, f.Name, other, f.Path)
					continue
				}
				res[id] = accounts.ImportResource{SyncthingID: id, Kind: "shared", Name: f.Name, Path: f.Path}
				byPath[f.Path] = id
			}
			all := len(mem) > 0 || cand[id]
			for _, m := range mem {
				all = all && offered[m][id]
			}
			if !all {
				report("grupo %s: o cartafol %s non se ofrecía a todos os membros; concédese a cada usuario que o tiña", g.Name, f.Name)
				continue
			}
			ig.Write = append(ig.Write, id)
			for _, m := range mem {
				if viaGroup[m] == nil {
					viaGroup[m] = map[string]bool{}
				}
				viaGroup[m][id] = true
			}
		}
		out.Groups = append(out.Groups, ig)
	}

	for _, u := range users {
		e := u.effective()
		x := extra[u.Username]
		iu := accounts.ImportUser{
			Name:         u.Username,
			PasswordHash: x.password,
			Description:  x.description,
			Disabled:     u.status != 1,
			WebAllowed:   e.webClientAllowed(),
			Groups:       members2(u.Groups),
		}
		if u.expiration > 0 {
			iu.ExpiresAt = time.UnixMilli(u.expiration)
		}
		if x.createdAt > 0 {
			iu.CreatedAt = time.UnixMilli(x.createdAt)
		}
		if x.lastLogin > 0 {
			iu.LastLogin = time.UnixMilli(x.lastLogin)
		}
		if !iu.WebAllowed {
			report("usuario %s: non podía entrar no WebClient; impórtase sen acceso á web nin sincronización", u.Username)
		}
		switch {
		case x.password == "":
			report("usuario %s: sen contrasinal en SFTPGo; pon un no panel para que poida entrar", u.Username)
		case !supportedHash(x.password):
			report("usuario %s: contrasinal en formato non soportado; cámbiao no panel", u.Username)
		}
		for id := range offered[u.Username] {
			if !viaGroup[u.Username][id] {
				iu.Write = append(iu.Write, id)
			}
		}
		slices.Sort(iu.Write)
		out.Users = append(out.Users, iu)
	}
	for _, r := range res {
		out.Resources = append(out.Resources, r)
	}
	slices.SortFunc(out.Resources, func(a, b accounts.ImportResource) int { return strings.Compare(a.SyncthingID, b.SyncthingID) })

	admins, err := d.loadAdmins(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range admins {
		switch {
		case a.status != 1:
			report("administrador %s: desactivado; non se importa", a.name)
		case a.role || !slices.Contains(a.perms, "*"):
			report("administrador %s: con rol ou permisos limitados; non se importa (o panel non ten roles)", a.name)
		default:
			out.Admins = append(out.Admins, accounts.ImportAdmin{Name: a.name, PasswordHash: a.password})
		}
	}
	return out, nil
}

// members2: grupos de pertenza efectiva (primario e secundario) do usuario.
func members2(gs []rawGroup) []string {
	var out []string
	for _, g := range gs {
		if g.Name != SyncthingGroup && g.Type != groupMembership {
			out = append(out, g.Name)
		}
	}
	return out
}

func supportedHash(h string) bool {
	for _, p := range []string{"$argon2id$", "$2a$", "$2b$", "$2y$"} {
		if strings.HasPrefix(h, p) {
			return true
		}
	}
	return false
}

type userExtra struct {
	password, description string
	createdAt, lastLogin  int64
}

func (d *Directory) userExtra(ctx context.Context) (map[string]userExtra, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT username, COALESCE(password, ''), COALESCE(description, ''),
		created_at, last_login FROM `+d.table("users")+` WHERE deleted_at = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]userExtra{}
	for rows.Next() {
		var name string
		var x userExtra
		if err := rows.Scan(&name, &x.password, &x.description, &x.createdAt, &x.lastLogin); err != nil {
			return nil, err
		}
		out[name] = x
	}
	return out, rows.Err()
}

type exportGroup struct {
	rawGroup
	description string
}

// candidates: IDs que o grupo ofrecería a un membro sen nada propio. Decide
// os grupos sen membros (non hai a quen comparar).
func (g *exportGroup) candidates() map[string]bool {
	if g.hasPlaceholders() {
		return map[string]bool{}
	}
	rg := g.rawGroup
	rg.Type = groupSecondary
	out := map[string]bool{}
	for _, f := range resources(&rawUser{Username: "x", Provider: localProvider, Groups: []rawGroup{rg}}) {
		out[f.ID] = true
	}
	return out
}

func (g *exportGroup) hasPlaceholders() bool {
	for _, f := range g.Folders {
		if strings.Contains(f.Path+f.VirtualPath, "%") {
			return true
		}
	}
	return false
}

func (d *Directory) loadGroups(ctx context.Context) ([]exportGroup, error) {
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	folders := map[int64][]rawFolder{}
	err = queryFolders(ctx, tx, `SELECT m.group_id, m.virtual_path, f.name, COALESCE(f.path, ''), COALESCE(f.filesystem, '')
		FROM `+d.table("groups_folders_mapping")+` m JOIN `+d.table("folders")+` f ON f.id = m.folder_id
		ORDER BY m.group_id, m.sort_order, m.id`, func(owner int64, f rawFolder) {
		folders[owner] = append(folders[owner], f)
	})
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, name, COALESCE(description, ''), COALESCE(user_settings, '')
		FROM `+d.table("groups")+` ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exportGroup
	for rows.Next() {
		var id int64
		var g exportGroup
		var settings string
		if err := rows.Scan(&id, &g.Name, &g.description, &settings); err != nil {
			return nil, err
		}
		g.Folders = folders[id]
		if settings != "" {
			var s struct {
				Permissions map[string][]string `json:"permissions"`
			}
			if err := json.Unmarshal([]byte(settings), &s); err != nil {
				return nil, fmt.Errorf("grupo %s: %w", g.Name, err)
			}
			g.Permissions = s.Permissions
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

type exportAdmin struct {
	name, password string
	status         int
	role           bool
	perms          []string
}

func (d *Directory) loadAdmins(ctx context.Context) ([]exportAdmin, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT username, password, status, role_id IS NOT NULL, permissions
		FROM `+d.table("admins")+` ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exportAdmin
	for rows.Next() {
		var a exportAdmin
		var perms string
		if err := rows.Scan(&a.name, &a.password, &a.status, &a.role, &perms); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(perms), &a.perms); err != nil {
			return nil, fmt.Errorf("administrador %s: permisos: %w", a.name, err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
