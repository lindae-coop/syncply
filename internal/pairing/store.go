package pairing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// State é o rexistro propio do servidor: Syncthing non sabe que varios
// Device IDs son do mesmo usuario.
type State struct {
	Users map[string]*UserState `json:"users"`
	// Carpetas de Syncthing creadas por este servizo (ordenadas).
	Folders []string `json:"folders,omitempty"`
}

type UserState struct {
	// Segredo (base32) do código de vinculación que o usuario ve na web de
	// pairsrv. Créase a primeira vez que se mostra o código.
	Secret string `json:"secret,omitempty"`
	// Último contador TOTP aceptado: impide reutilizar un código.
	LastOTPCounter int64     `json:"lastOtpCounter"`
	Failures       int       `json:"failures"`
	LockedUntil    time.Time `json:"lockedUntil,omitzero"`
	Devices        []Device  `json:"devices"`
}

type Device struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	AddedAt   time.Time `json:"addedAt"`
	TokenHash string    `json:"tokenHash"` // sha256 do token do equipo
}

// StateStore garda o State. O servizo ten o estado en memoria e chama a
// Save despois de cada cambio co estado enteiro.
type StateStore interface {
	Load(ctx context.Context) (*State, error)
	Save(ctx context.Context, s *State) error
}

func newState() *State { return &State{Users: map[string]*UserState{}} }

func (s *State) empty() bool { return len(s.Users) == 0 && len(s.Folders) == 0 }

// JSONStore é o almacén das versións ata v0.5.x (state.json). Só se usa
// para importalo e nas probas.
type JSONStore struct{ Path string }

func (j JSONStore) Load(context.Context) (*State, error) {
	s := newState()
	b, err := os.ReadFile(j.Path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, err
	}
	if s.Users == nil {
		s.Users = map[string]*UserState{}
	}
	return s, nil
}

// Save escribe de forma atómica (temporal + rename).
func (j JSONStore) Save(_ context.Context, s *State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.Path), 0o700); err != nil {
		return err
	}
	tmp := j.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, j.Path)
}

// SQLStore garda o estado nas táboas pairing_users, devices e
// managed_folders (migración 0001 de internal/store). Save reescribe as
// táboas nunha transacción: o estado é pequeno (grupos pequenos).
type SQLStore struct{ DB *sql.DB }

func (q SQLStore) Load(ctx context.Context) (*State, error) {
	s := newState()
	rows, err := q.DB.QueryContext(ctx, `SELECT name, secret, last_otp_counter, failures, locked_until FROM pairing_users`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var locked sql.NullString
		us := &UserState{}
		if err := rows.Scan(&name, &us.Secret, &us.LastOTPCounter, &us.Failures, &locked); err != nil {
			rows.Close()
			return nil, err
		}
		if locked.Valid {
			if us.LockedUntil, err = time.Parse(time.RFC3339Nano, locked.String); err != nil {
				rows.Close()
				return nil, fmt.Errorf("locked_until de %q: %w", name, err)
			}
		}
		s.Users[name] = us
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.DB.QueryContext(ctx, `SELECT user_name, id, name, added_at, token_hash FROM devices ORDER BY user_name, pos`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var user, added string
		var d Device
		if err := rows.Scan(&user, &d.ID, &d.Name, &added, &d.TokenHash); err != nil {
			rows.Close()
			return nil, err
		}
		if d.AddedAt, err = time.Parse(time.RFC3339Nano, added); err != nil {
			rows.Close()
			return nil, fmt.Errorf("added_at de %q: %w", d.ID, err)
		}
		s.Users[user].Devices = append(s.Users[user].Devices, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.DB.QueryContext(ctx, `SELECT id FROM managed_folders ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		s.Folders = append(s.Folders, id)
	}
	return s, rows.Err()
}

func (q SQLStore) Save(ctx context.Context, s *State) error {
	tx, err := q.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{`DELETE FROM devices`, `DELETE FROM pairing_users`, `DELETE FROM managed_folders`} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for name, us := range s.Users {
		var locked any
		if !us.LockedUntil.IsZero() {
			locked = us.LockedUntil.UTC().Format(time.RFC3339Nano)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pairing_users (name, secret, last_otp_counter, failures, locked_until) VALUES (?, ?, ?, ?, ?)`,
			name, us.Secret, us.LastOTPCounter, us.Failures, locked); err != nil {
			return err
		}
		for i, d := range us.Devices {
			if _, err := tx.ExecContext(ctx, `INSERT INTO devices (id, user_name, pos, name, added_at, token_hash) VALUES (?, ?, ?, ?, ?, ?)`,
				d.ID, name, i, d.Name, d.AddedAt.UTC().Format(time.RFC3339Nano), d.TokenHash); err != nil {
				return fmt.Errorf("equipo %s: %w", d.ID, err)
			}
		}
	}
	for _, id := range s.Folders {
		if _, err := tx.ExecContext(ctx, `INSERT INTO managed_folders (id) VALUES (?)`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ImportedSuffix engádese ao nome de state.json unha vez importado.
const ImportedSuffix = ".migrado"

// ImportJSONState pasa o state.json das versións ata v0.5.x a dst, se
// existe e dst está baleiro, e renoméao a <path>.migrado. Se dst xa ten
// datos, non toca nada e só avisa (pode ser un state.json restaurado a man).
func ImportJSONState(ctx context.Context, path string, dst StateStore) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	cur, err := dst.Load(ctx)
	if err != nil {
		return err
	}
	if !cur.empty() {
		log.Printf("aviso: %s non se importa porque a BD xa ten estado; bórrao se sobra", path)
		return nil
	}
	old, err := JSONStore{path}.Load(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := dst.Save(ctx, old); err != nil {
		return fmt.Errorf("importando %s: %w", path, err)
	}
	if err := os.Rename(path, path+ImportedSuffix); err != nil {
		return err
	}
	n := 0
	for _, us := range old.Users {
		n += len(us.Devices)
	}
	log.Printf("importado %s: %d usuarios, %d equipos, %d carpetas", path, len(old.Users), n, len(old.Folders))
	return nil
}

func (s *State) userState(name string) *UserState {
	us := s.Users[name]
	if us == nil {
		us = &UserState{}
		s.Users[name] = us
	}
	return us
}

// owner devolve o usuario e o índice do dispositivo con ese ID.
func (s *State) owner(deviceID string) (string, int) {
	for name, us := range s.Users {
		for i, d := range us.Devices {
			if d.ID == deviceID {
				return name, i
			}
		}
	}
	return "", -1
}
