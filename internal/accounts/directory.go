package accounts

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/lindae-coop/syncply/internal/pairing"
)

// activeCond: usuarios que poden entrar e sincronizar (o mesmo criterio en
// Snapshot e CheckPassword).
const activeCond = `u.disabled = 0 AND u.web_allowed = 1 AND (u.expires_at IS NULL OR u.expires_at > ?)`

// Snapshot implementa pairing.Directory: os usuarios activos e os recursos
// nos que teñen escritura, directamente ou por un grupo.
func (s *Service) Snapshot(ctx context.Context) (*pairing.Snapshot, error) {
	snap := &pairing.Snapshot{}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.nowMs()
		rows, err := tx.QueryContext(ctx, `SELECT u.name FROM users u WHERE `+activeCond+` ORDER BY u.name`, now)
		if err != nil {
			return err
		}
		idx := map[string]int{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			idx[name] = len(snap.Users)
			snap.Users = append(snap.Users, pairing.User{Name: name})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		rows, err = tx.QueryContext(ctx, `SELECT DISTINCT u.name, r.syncthing_id, r.kind, r.name, r.path
			FROM users u
			JOIN grants g ON g.perm = 'write' AND (
				(g.subject_type = 'user' AND g.subject_id = u.id) OR
				(g.subject_type = 'group' AND g.subject_id IN (SELECT group_id FROM group_members WHERE user_id = u.id)))
			JOIN resources r ON r.id = g.resource_id
			WHERE `+activeCond+` ORDER BY u.name, r.syncthing_id`, now)
		if err != nil {
			return err
		}
		defer rows.Close()
		folders := map[string]bool{}
		for rows.Next() {
			var user, id, kind, name, path string
			if err := rows.Scan(&user, &id, &kind, &name, &path); err != nil {
				return err
			}
			if !folders[id] {
				folders[id] = true
				label := name
				if kind == "home" {
					label = name + " (persoal)"
				}
				snap.Folders = append(snap.Folders, pairing.Folder{ID: id, Label: label, Path: path})
			}
			u := &snap.Users[idx[user]]
			u.Folders = append(u.Folders, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(snap.Folders, func(a, b pairing.Folder) int { return strings.Compare(a.ID, b.ID) })
	s.warnNested(snap.Folders)
	return snap, nil
}

// warnNested avisa de recursos aniñados no disco, que Syncthing non xestiona ben.
func (s *Service) warnNested(fs []pairing.Folder) {
	for _, a := range fs {
		for _, b := range fs {
			if a.ID != b.ID && strings.HasPrefix(b.Path, strings.TrimRight(a.Path, "/")+"/") {
				s.logf("AVISO: %s (%s) está dentro de %s (%s)", b.ID, b.Path, a.ID, a.Path)
			}
		}
	}
}

// CheckPassword implementa pairing.PasswordChecker. otp ignórase (era o
// segundo factor de SFTPGo). Usuarios desactivados, caducados ou sen acceso
// á web → ErrBadLogin, igual ca un contrasinal incorrecto.
func (s *Service) CheckPassword(ctx context.Context, user, password, _ string) error {
	return s.checkPassword(ctx, "users", `SELECT u.id, u.password_hash, `+activeCond+` FROM users u WHERE u.name = ?`,
		[]any{s.nowMs(), user}, password)
}

// checkPassword comproba o contrasinal dunha fila de users ou admins e, se
// é correcto, anota o acceso e rehashéao se fai falta.
func (s *Service) checkPassword(ctx context.Context, table, query string, args []any, password string) error {
	var id int64
	var hash string
	var active bool
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&id, &hash, &active)
	if errors.Is(err, sql.ErrNoRows) {
		verifyPassword(dummyHash, password)
		return pairing.ErrBadLogin
	}
	if err != nil {
		return err
	}
	if hash == "" {
		verifyPassword(dummyHash, password)
		return pairing.ErrBadLogin
	}
	ok, rehash, err := verifyPassword(hash, password)
	if err != nil {
		s.logf("accounts: %s %d: hash non válido: %v", table, id, err)
		return pairing.ErrBadLogin
	}
	if !ok || !active {
		return pairing.ErrBadLogin
	}
	// O que segue é auxiliar: un erro non impide entrar.
	if _, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET last_login = ? WHERE id = ?`, s.nowMs(), id); err != nil {
		s.logf("accounts: anotando o acceso: %v", err)
	}
	if rehash {
		if h, err := HashPassword(password); err == nil {
			if _, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET password_hash = ? WHERE id = ? AND password_hash = ?`, h, id, hash); err != nil {
				s.logf("accounts: rehash: %v", err)
			}
		}
	}
	return nil
}
