package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ImportData son as contas que trae outro sistema (SFTPGo, ver
// internal/sftpgo/export.go), xa traducidas ao modelo de Syncply.
type ImportData struct {
	Source    string // p. ex. "sftpgo"
	Users     []ImportUser
	Admins    []ImportAdmin
	Groups    []ImportGroup
	Resources []ImportResource
	// Report: o que non se puido importar tal cal, para o administrador.
	Report []string
}

type ImportUser struct {
	Name         string
	PasswordHash string // bcrypt ou argon2id PHC; outros formatos non permiten entrar
	Description  string
	Disabled     bool
	WebAllowed   bool
	ExpiresAt    time.Time // cero: sen caducidade
	CreatedAt    time.Time
	LastLogin    time.Time
	Groups       []string
	Write        []string // syncthing_id dos recursos con escritura directa
}

type ImportAdmin struct {
	Name, PasswordHash string
}

type ImportGroup struct {
	Name, Description string
	Write             []string // syncthing_id
}

type ImportResource struct {
	SyncthingID string
	Kind        string // "home" ou "shared"
	Name, Path  string
}

// ImportRecord é o que se garda en settings tras importar.
type ImportRecord struct {
	Source    string    `json:"source"`
	At        time.Time `json:"at"`
	Users     int       `json:"users"`
	Admins    int       `json:"admins"`
	Groups    int       `json:"groups"`
	Resources int       `json:"resources"`
	Report    []string  `json:"report"`
}

var ErrNotEmpty = errors.New("xa hai contas en Syncply")

func importKey(source string) string { return source + "_import" }

// Imported devolve o rexistro da importación desde source, ou nil.
func (s *Service) Imported(ctx context.Context, source string) (*ImportRecord, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, importKey(source)).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r ImportRecord
	if err := json.Unmarshal([]byte(v), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Empty: sen usuarios, grupos nin recursos (os administradores non contan:
// pode habelos creados desde a configuración).
func (s *Service) Empty(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM users) + (SELECT COUNT(*) FROM groups) +
		(SELECT COUNT(*) FROM resources)`).Scan(&n)
	return n == 0, err
}

func msOrNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

// Import carga d nunha soa transacción e garda a marca. Só nunha BD sen
// contas (ErrNotEmpty) e só unha vez por orixe. Os nomes non se validan con
// ValidName: veñen doutro sistema e deben quedar igual (os que o panel non
// acepta mencionanse no informe).
func (s *Service) Import(ctx context.Context, d *ImportData) (*ImportRecord, error) {
	rec := &ImportRecord{Source: d.Source, At: s.now().UTC(), Users: len(d.Users), Groups: len(d.Groups),
		Resources: len(d.Resources), Report: append([]string{}, d.Report...)}
	for _, u := range d.Users {
		if !ValidName(u.Name) {
			rec.Report = append(rec.Report, fmt.Sprintf("usuario %q: o nome non se pode xestionar desde o panel", u.Name))
		}
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key = ?`, importKey(d.Source)).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("xa se importou desde %s", d.Source)
		}
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM users) + (SELECT COUNT(*) FROM groups) +
			(SELECT COUNT(*) FROM resources)`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNotEmpty
		}
		now := s.nowMs()
		resIDs := map[string]int64{}
		for _, r := range d.Resources {
			res, err := tx.ExecContext(ctx, `INSERT INTO resources (kind, name, path, syncthing_id, description, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`, r.Kind, r.Name, r.Path, r.SyncthingID, "Importado de "+d.Source, now)
			if err != nil {
				return fmt.Errorf("recurso %s: %w", r.SyncthingID, err)
			}
			resIDs[r.SyncthingID], _ = res.LastInsertId()
		}
		grant := func(stID, typ string, subject int64) error {
			rid, ok := resIDs[stID]
			if !ok {
				return fmt.Errorf("recurso descoñecido %s", stID)
			}
			_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO grants (resource_id, subject_type, subject_id, perm)
				VALUES (?, ?, ?, 'write')`, rid, typ, subject)
			return err
		}
		groupIDs := map[string]int64{}
		for _, g := range d.Groups {
			res, err := tx.ExecContext(ctx, `INSERT INTO groups (name, description, created_at) VALUES (?, ?, ?)`, g.Name, g.Description, now)
			if err != nil {
				return fmt.Errorf("grupo %s: %w", g.Name, err)
			}
			gid, _ := res.LastInsertId()
			groupIDs[g.Name] = gid
			for _, id := range g.Write {
				if err := grant(id, "group", gid); err != nil {
					return fmt.Errorf("grupo %s: %w", g.Name, err)
				}
			}
		}
		for _, u := range d.Users {
			created := u.CreatedAt
			if created.IsZero() {
				created = s.now()
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO users (name, password_hash, disabled, expires_at, web_allowed,
				description, created_at, last_login) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				u.Name, u.PasswordHash, u.Disabled, msOrNil(u.ExpiresAt), u.WebAllowed, u.Description,
				created.UnixMilli(), msOrNil(u.LastLogin))
			if err != nil {
				return fmt.Errorf("usuario %s: %w", u.Name, err)
			}
			uid, _ := res.LastInsertId()
			for _, g := range u.Groups {
				gid, ok := groupIDs[g]
				if !ok {
					return fmt.Errorf("usuario %s: grupo descoñecido %s", u.Name, g)
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO group_members (group_id, user_id) VALUES (?, ?)`, gid, uid); err != nil {
					return err
				}
			}
			for _, id := range u.Write {
				if err := grant(id, "user", uid); err != nil {
					return fmt.Errorf("usuario %s: %w", u.Name, err)
				}
			}
		}
		for _, a := range d.Admins {
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO admins (name, password_hash, created_at) VALUES (?, ?, ?)`,
				a.Name, a.PasswordHash, now)
			if err != nil {
				return fmt.Errorf("administrador %s: %w", a.Name, err)
			}
			if n, _ := res.RowsAffected(); n == 1 {
				rec.Admins++
			} else {
				rec.Report = append(rec.Report, fmt.Sprintf("administrador %q: xa existía en Syncply; consérvase o seu contrasinal", a.Name))
			}
		}
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)`, importKey(d.Source), string(b))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.changed()
	return rec, nil
}
