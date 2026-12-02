package accounts

import (
	"context"
	"database/sql"

	"github.com/lindae-coop/syncply/internal/pairing"
)

// Resource é un recurso tal como o ve un usuario.
type Resource struct {
	ID          int64
	SyncthingID string
	Kind        string // "home" ou "shared"
	Name, Path  string
	Write       bool // escritura (por si ou por algún grupo)
}

// Label é o nome que se mostra.
func (r *Resource) Label() string {
	if r.Kind == "home" {
		return r.Name + " (persoal)"
	}
	return r.Name
}

// UserResources devolve os recursos do usuario, ordenados pola etiqueta.
// Usuario inexistente, desactivado, caducado ou sen web: ErrUnauthorized.
func (s *Service) UserResources(ctx context.Context, user string) ([]Resource, error) {
	var out []Resource
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.nowMs()
		var uid int64
		err := tx.QueryRowContext(ctx, `SELECT u.id FROM users u WHERE u.name = ? AND `+activeCond, user, now).Scan(&uid)
		if err == sql.ErrNoRows {
			return pairing.ErrUnauthorized
		}
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT r.id, r.syncthing_id, r.kind, r.name, r.path, MAX(g.perm = 'write')
			FROM grants g JOIN resources r ON r.id = g.resource_id
			WHERE (g.subject_type = 'user' AND g.subject_id = ?) OR
			      (g.subject_type = 'group' AND g.subject_id IN (SELECT group_id FROM group_members WHERE user_id = ?))
			GROUP BY r.id ORDER BY r.kind = 'shared', r.name`, uid, uid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r Resource
			if err := rows.Scan(&r.ID, &r.SyncthingID, &r.Kind, &r.Name, &r.Path, &r.Write); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}

// AllResources devolve todos os recursos (para tarefas de mantemento coma
// baleirar as papeleiras).
func (s *Service) AllResources(ctx context.Context) ([]Resource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, syncthing_id, kind, name, path FROM resources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Resource
	for rows.Next() {
		var r Resource
		if err := rows.Scan(&r.ID, &r.SyncthingID, &r.Kind, &r.Name, &r.Path); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
