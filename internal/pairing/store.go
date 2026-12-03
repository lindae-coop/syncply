package pairing

import (
	"context"
	"database/sql"
	"fmt"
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
