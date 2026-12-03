// Package accounts xestiona as contas de Syncply: usuarios, administradores,
// grupos, recursos (directorios do disco) e quen pode usar cada un. Substitúe
// a SFTPGo (ver PLAN-SEN-SFTPGO.md).
//
// Implementa as interfaces de pairing: Directory (que se sincroniza e con
// quen), PasswordChecker (login da web) e AdminBackend (panel /admin/).
// As táboas están na migración 0002 de internal/store.
package accounts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"log"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lindae-coop/syncply/internal/pairing"
)

// Nomes de usuarios, grupos e recursos: ASCII sen espazos (van en rutas do
// disco). O mesmo ca o panel.
// DataDir é onde se monta o disco dos recursos en pairsrv e no Syncthing do
// servidor. Ata v0.6.x era OldDataDir (herdado de SFTPGo); a migración 0004
// de internal/store pasa as rutas gardadas.
const (
	DataDir    = "/srv/syncply/data"
	OldDataDir = "/srv/sftpgo/data"
)

// MovedDataPath traduce unha ruta baixo OldDataDir á mesma baixo DataDir
// (configuracións anteriores a v0.7.0); as demais quedan igual.
func MovedDataPath(p string) string {
	if p == OldDataDir {
		return DataDir
	}
	if rest, ok := strings.CutPrefix(p, OldDataDir+"/"); ok {
		return DataDir + "/" + rest
	}
	return p
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func ValidName(name string) bool { return nameRe.MatchString(name) }

type Options struct {
	// Directorio onde se crean os recursos dos grupos novos
	// (<GroupsDir>/<grupo>). Absoluto e limpo.
	GroupsDir string
}

type Service struct {
	db   *sql.DB
	opts Options
	now  func() time.Time
	logf func(format string, args ...any)

	mu       sync.Mutex
	onChange []func()
}

func New(db *sql.DB, opts Options) (*Service, error) {
	if d := opts.GroupsDir; !path.IsAbs(d) || path.Clean(d) != d || d == "/" {
		return nil, fmt.Errorf("accounts: groupsDir non válido %q (ten que ser absoluto e limpo)", d)
	}
	return &Service{db: db, opts: opts, now: time.Now, logf: log.Printf}, nil
}

// OnChange rexistra f para despois de cada cambio que afecte ao que se
// sincroniza (usuarios, grupos, recursos). f non debe bloquear.
func (s *Service) OnChange(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = append(s.onChange, f)
}

func (s *Service) changed() {
	s.mu.Lock()
	fs := slices.Clone(s.onChange)
	s.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

func (s *Service) nowMs() int64 { return s.now().UnixMilli() }

func badRequest(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{pairing.ErrBadRequest}, a...)...)
}

func (s *Service) tx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func userID(ctx context.Context, tx *sql.Tx, name string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: o usuario %q", pairing.ErrNoSuch, name)
	}
	return id, err
}

func groupIDs(ctx context.Context, tx *sql.Tx, names []string) ([]int64, error) {
	var ids []int64
	for _, g := range slices.Compact(slices.Sorted(slices.Values(names))) {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM groups WHERE name = ?`, g).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, badRequest("non existe o grupo %q", g)
		}
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func setMembership(ctx context.Context, tx *sql.Tx, user int64, groups []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE user_id = ?`, user); err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := tx.ExecContext(ctx, `INSERT INTO group_members (group_id, user_id) VALUES (?, ?)`, g, user); err != nil {
			return err
		}
	}
	return nil
}

// CreateUser crea un usuario activo, sen recurso persoal, membro de groups.
func (s *Service) CreateUser(ctx context.Context, name, password string, groups []string) error {
	if !ValidName(name) {
		return badRequest("nome de usuario non válido %q", name)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE name = ?`, name).Scan(&n)
		if n > 0 {
			return badRequest("xa existe un usuario chamado %q", name)
		}
		gids, err := groupIDs(ctx, tx, groups)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO users (name, password_hash, created_at, description) VALUES (?, ?, ?, ?)`,
			name, hash, s.nowMs(), "Creado no panel de Syncply")
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return setMembership(ctx, tx, id, gids)
	})
	if err == nil {
		s.changed()
	}
	return err
}

func (s *Service) SetPassword(ctx context.Context, name, password string) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE name = ?`, hash, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: o usuario %q", pairing.ErrNoSuch, name)
	}
	return nil
}

// SetEnabled activa ou desactiva o usuario.
func (s *Service) SetEnabled(ctx context.Context, name string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET disabled = ? WHERE name = ?`, !enabled, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: o usuario %q", pairing.ErrNoSuch, name)
	}
	s.changed()
	return nil
}

// SetGroups deixa groups como os grupos do usuario.
func (s *Service) SetGroups(ctx context.Context, name string, groups []string) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		uid, err := userID(ctx, tx, name)
		if err != nil {
			return err
		}
		gids, err := groupIDs(ctx, tx, groups)
		if err != nil {
			return err
		}
		return setMembership(ctx, tx, uid, gids)
	})
	if err == nil {
		s.changed()
	}
	return err
}

// DeleteUser borra o usuario e o seu recurso persoal, se o ten (só a
// entrada: os ficheiros quedan no disco).
func (s *Service) DeleteUser(ctx context.Context, name string) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		uid, err := userID(ctx, tx, name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE kind = 'home' AND id IN
			(SELECT resource_id FROM grants WHERE subject_type = 'user' AND subject_id = ?)`, uid); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, uid)
		return err
	})
	if err == nil {
		s.changed()
	}
	return err
}

// newSyncthingID xera o ID de Syncthing dun recurso novo. Os importados de
// SFTPGo conservan o seu (sftpgo-home-…, sftpgo-folder-…).
func newSyncthingID() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "syncply-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

// CreateGroup crea un grupo cun único recurso co mesmo nome en
// <GroupsDir>/<nome>, con escritura para os membros. O directorio créao o
// Syncthing do servidor ao compartilo.
func (s *Service) CreateGroup(ctx context.Context, name, description string) error {
	if !ValidName(name) {
		return badRequest("nome de grupo non válido %q", name)
	}
	stID, err := newSyncthingID()
	if err != nil {
		return err
	}
	dir := path.Join(s.opts.GroupsDir, name)
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM groups WHERE name = ?) +
			(SELECT COUNT(*) FROM resources WHERE (kind = 'shared' AND name = ?) OR path = ?)`, name, name, dir).Scan(&n)
		if n > 0 {
			return pairing.ErrExists
		}
		now := s.nowMs()
		res, err := tx.ExecContext(ctx, `INSERT INTO groups (name, description, created_at) VALUES (?, ?, ?)`, name, description, now)
		if err != nil {
			return err
		}
		gid, _ := res.LastInsertId()
		res, err = tx.ExecContext(ctx, `INSERT INTO resources (kind, name, path, syncthing_id, description, created_at)
			VALUES ('shared', ?, ?, ?, ?, ?)`, name, dir, stID, "Recurso do grupo "+name, now)
		if err != nil {
			return err
		}
		rid, _ := res.LastInsertId()
		_, err = tx.ExecContext(ctx, `INSERT INTO grants (resource_id, subject_type, subject_id, perm) VALUES (?, 'group', ?, 'write')`, rid, gid)
		return err
	})
	if err == nil {
		s.changed()
	}
	return err
}

// DeleteGroup borra un grupo sen membros creado polo panel e o seu recurso
// (a entrada; os ficheiros quedan no disco).
func (s *Service) DeleteGroup(ctx context.Context, name string) error {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var gid int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM groups WHERE name = ?`, name).Scan(&gid)
		if errors.Is(err, sql.ErrNoRows) {
			return pairing.ErrNoSuch
		}
		if err != nil {
			return err
		}
		res, err := groupResources(ctx, tx, gid)
		if err != nil {
			return err
		}
		if !managed(name, res) {
			return badRequest("o grupo %q non ten o formato do panel (un único recurso co seu nome)", name)
		}
		var members int
		tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM group_members WHERE group_id = ?`, gid).Scan(&members)
		if members > 0 {
			return pairing.ErrGroupInUse
		}
		// O recurso só se borra se ninguén máis o usa.
		var others int
		tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM grants WHERE resource_id = ? AND NOT (subject_type = 'group' AND subject_id = ?)`,
			res[0].id, gid).Scan(&others)
		if others == 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM resources WHERE id = ?`, res[0].id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, gid)
		return err
	})
	if err == nil {
		s.changed()
	}
	return err
}

type resource struct {
	id         int64
	kind, name string
	path, stID string
	perm       string
}

func groupResources(ctx context.Context, tx *sql.Tx, gid int64) ([]resource, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.kind, r.name, r.path, r.syncthing_id, g.perm
		FROM grants g JOIN resources r ON r.id = g.resource_id
		WHERE g.subject_type = 'group' AND g.subject_id = ? ORDER BY r.name`, gid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []resource
	for rows.Next() {
		var r resource
		if err := rows.Scan(&r.id, &r.kind, &r.name, &r.path, &r.stID, &r.perm); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// managed: o grupo ten o formato que crea o panel.
func managed(group string, res []resource) bool {
	return len(res) == 1 && res[0].kind == "shared" && res[0].name == group
}

// Users lista os usuarios para o panel.
func (s *Service) Users(ctx context.Context) ([]pairing.AdminUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.name, u.disabled, u.last_login, g.name
		FROM users u LEFT JOIN group_members m ON m.user_id = u.id LEFT JOIN groups g ON g.id = m.group_id
		ORDER BY u.name, g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pairing.AdminUser
	for rows.Next() {
		var name string
		var disabled bool
		var last sql.NullInt64
		var group sql.NullString
		if err := rows.Scan(&name, &disabled, &last, &group); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			u := pairing.AdminUser{Name: name, Enabled: !disabled}
			if last.Valid {
				u.LastLogin = time.UnixMilli(last.Int64)
			}
			out = append(out, u)
		}
		if group.Valid {
			out[len(out)-1].Groups = append(out[len(out)-1].Groups, group.String)
		}
	}
	return out, rows.Err()
}

// Groups lista os grupos para o panel.
func (s *Service) Groups(ctx context.Context) ([]pairing.AdminGroup, error) {
	var out []pairing.AdminGroup
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, description FROM groups ORDER BY name`)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			var g pairing.AdminGroup
			if err := rows.Scan(&id, &g.Name, &g.Description); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			out = append(out, g)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i, gid := range ids {
			res, err := groupResources(ctx, tx, gid)
			if err != nil {
				return err
			}
			g := &out[i]
			for _, r := range res {
				g.Folders = append(g.Folders, pairing.AdminFolder{Name: r.name, VirtualPath: "/" + r.name, Path: r.path})
			}
			g.Managed = managed(g.Name, res)
			mrows, err := tx.QueryContext(ctx, `SELECT u.name FROM group_members m JOIN users u ON u.id = m.user_id
				WHERE m.group_id = ? ORDER BY u.name`, gid)
			if err != nil {
				return err
			}
			for mrows.Next() {
				var m string
				if err := mrows.Scan(&m); err != nil {
					mrows.Close()
					return err
				}
				g.Members = append(g.Members, m)
			}
			mrows.Close()
			if err := mrows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
