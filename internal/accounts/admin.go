package accounts

import (
	"context"
	"database/sql"
	"time"

	"github.com/lindae-coop/syncply/internal/pairing"
)

// AdminBackend devolve o acceso ao panel /admin/ cos administradores da
// táboa admins.
func (s *Service) AdminBackend() pairing.AdminBackend { return adminBackend{s} }

type adminBackend struct{ s *Service }

func (b adminBackend) Login(ctx context.Context, user, password, _ string) (pairing.AdminSession, error) {
	err := b.s.checkPassword(ctx, "admins", `SELECT id, password_hash, 1 FROM admins WHERE name = ?`, []any{user}, password)
	if err != nil {
		return nil, err
	}
	return adminSession{b.s}, nil
}

// adminSession: as operacións do panel son as do servizo. Sen caducidade
// propia (a web pecha a sesión por inactividade).
type adminSession struct{ *Service }

func (adminSession) Expires() time.Time { return time.Time{} }

// EnsureAdmin crea o administrador name se aínda non hai ningún (primeira
// instalación). Devolve se o creou.
func (s *Service) EnsureAdmin(ctx context.Context, name, password string) (bool, error) {
	if !ValidName(name) {
		return false, badRequest("nome de administrador non válido %q", name)
	}
	if password == "" {
		return false, badRequest("falta o contrasinal do administrador")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	created := false
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM admins`).Scan(&n); err != nil || n > 0 {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO admins (name, password_hash, created_at) VALUES (?, ?, ?)`, name, hash, s.nowMs())
		created = err == nil
		return err
	})
	return created, err
}

// SetAdminPassword crea o administrador ou cambia o seu contrasinal.
func (s *Service) SetAdminPassword(ctx context.Context, name, password string) error {
	if !ValidName(name) {
		return badRequest("nome de administrador non válido %q", name)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO admins (name, password_hash, created_at) VALUES (?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET password_hash = excluded.password_hash`, name, hash, s.nowMs())
	return err
}
