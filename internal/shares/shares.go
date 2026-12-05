// Package shares son as ligazóns públicas: un ficheiro ou unha carpeta dun
// recurso para quen teña a ligazón, ata unha data (obrigatoria), con
// contrasinal e número máximo de descargas opcionais. Táboa shares da
// migración 0005 de internal/store.
//
// Seguridade: do token (128 bits aleatorios) só se garda o SHA-256. En
// cada acceso compróbase que a ligazón non caducou, nin se revogou, nin
// esgotou as descargas, e que quen a creou segue activo e con escritura no
// recurso (sacalo do grupo desactiva as súas ligazóns). Que a ruta siga
// existindo dentro do recurso compróbao quen serve o contido
// (internal/files, con os.Root).
package shares

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/pairing"
)

var (
	// ErrNotFound: token descoñecido, caducado, revogado, esgotado ou sen
	// acceso de quen o creou. Para quen ten a ligazón é sempre o mesmo.
	ErrNotFound = errors.New("a ligazón non existe ou xa non é válida")
	ErrBad      = errors.New("datos non válidos")
)

// Settings son os límites que cambia o administrador (settings.shares).
type Settings struct {
	MaxDays  int   `json:"maxDays"`  // caducidade máxima
	MaxZipMB int64 `json:"maxZipMB"` // tamaño máximo dunha carpeta para descargala en zip
}

// DefaultDays é a caducidade proposta ao crear unha ligazón.
const DefaultDays = 7

var defaults = Settings{MaxDays: 30, MaxZipMB: 2048}

// Share é unha ligazón.
type Share struct {
	ID           int64
	Resource     accounts.Resource // do punto de vista de quen a creou
	Path         string            // relativa no recurso ('' = raíz)
	Dir          bool
	CreatedBy    string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	HasPassword  bool
	MaxDownloads int // 0 = sen límite
	Downloads    int
	LastAccess   time.Time
	RevokedAt    time.Time

	passwordHash string
}

// Name é o nome do que se comparte (o do recurso se é a raíz).
func (s Share) Name() string {
	if s.Path == "" {
		return s.Resource.Name
	}
	for i := len(s.Path) - 1; i >= 0; i-- {
		if s.Path[i] == '/' {
			return s.Path[i+1:]
		}
	}
	return s.Path
}

// Status é o estado para as listaxes.
func (s Share) Status(now time.Time) string {
	switch {
	case !s.RevokedAt.IsZero():
		return "revogada"
	case !now.Before(s.ExpiresAt):
		return "caducada"
	case s.MaxDownloads > 0 && s.Downloads >= s.MaxDownloads:
		return "esgotada"
	}
	return "activa"
}

// Active: aínda se pode usar (sen contar o acceso de quen a creou).
func (s Share) Active(now time.Time) bool { return s.Status(now) == "activa" }

// Resources devolve os recursos dun usuario (accounts.Service.UserResources).
type Resources func(ctx context.Context, user string) ([]accounts.Resource, error)

type Service struct {
	db        *sql.DB
	resources Resources
	now       func() time.Time
}

func New(db *sql.DB, resources Resources) *Service {
	return &Service{db: db, resources: resources, now: time.Now}
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMs(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64)
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// Settings devolve os límites (os de defecto se o administrador non os cambiou).
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'shares'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return Settings{}, err
	}
	st := defaults
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return Settings{}, err
	}
	return st, nil
}

func (s *Service) SetSettings(ctx context.Context, st Settings) error {
	if st.MaxDays < 1 || st.MaxDays > 3650 || st.MaxZipMB < 0 {
		return fmt.Errorf("%w: días entre 1 e 3650", ErrBad)
	}
	b, _ := json.Marshal(st)
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES ('shares', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, string(b))
	return err
}

// NewShare son os datos dunha ligazón nova.
type NewShare struct {
	ResourceID   int64
	Path         string
	Dir          bool
	Days         int
	Password     string // opcional
	MaxDownloads int    // 0 = sen límite
}

// Create crea a ligazón de user e devolve o token (non se garda: só se
// pode mostrar agora). Hai que ter escritura no recurso.
func (s *Service) Create(ctx context.Context, user string, n NewShare) (string, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	if n.Days < 1 || n.Days > st.MaxDays {
		return "", fmt.Errorf("%w: a caducidade ten que ser entre 1 e %d días", ErrBad, st.MaxDays)
	}
	if n.MaxDownloads < 0 || n.MaxDownloads > 1_000_000 {
		return "", fmt.Errorf("%w: número de descargas", ErrBad)
	}
	if res, err := s.writable(ctx, user, n.ResourceID); err != nil {
		return "", err
	} else if res == nil {
		return "", fmt.Errorf("%w: só se pode compartir nos recursos con permiso de escritura", ErrBad)
	}
	var pw string
	if n.Password != "" {
		if len([]rune(n.Password)) < 4 || len(n.Password) > 256 {
			return "", fmt.Errorf("%w: o contrasinal ten que ter polo menos 4 caracteres", ErrBad)
		}
		if pw, err = accounts.HashPassword(n.Password); err != nil {
			return "", err
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	now := s.now()
	kind := "file"
	if n.Dir {
		kind = "dir"
	}
	var maxDl any
	if n.MaxDownloads > 0 {
		maxDl = n.MaxDownloads
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO shares (token_hash, resource_id, path, kind, created_by, created_at, expires_at, password_hash, max_downloads)
		SELECT ?, ?, ?, ?, id, ?, ?, ?, ? FROM users WHERE name = ?`,
		hashToken(token), n.ResourceID, n.Path, kind, ms(now), ms(now.AddDate(0, 0, n.Days)), pw, maxDl, user)
	if err != nil {
		return "", err
	}
	return token, nil
}

// writable devolve o recurso id se user (activo) ten escritura nel.
func (s *Service) writable(ctx context.Context, user string, id int64) (*accounts.Resource, error) {
	list, err := s.resources(ctx, user)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id && list[i].Write {
			return &list[i], nil
		}
	}
	return nil, nil
}

const selectShare = `SELECT s.id, s.resource_id, s.path, s.kind = 'dir', u.name, s.created_at, s.expires_at,
	s.password_hash, COALESCE(s.max_downloads, 0), s.downloads, s.last_access, s.revoked_at, r.name, r.kind
	FROM shares s JOIN users u ON u.id = s.created_by JOIN resources r ON r.id = s.resource_id`

func scanShare(sc interface{ Scan(...any) error }) (*Share, error) {
	var sh Share
	var created, expires int64
	var last, revoked sql.NullInt64
	err := sc.Scan(&sh.ID, &sh.Resource.ID, &sh.Path, &sh.Dir, &sh.CreatedBy, &created, &expires,
		&sh.passwordHash, &sh.MaxDownloads, &sh.Downloads, &last, &revoked, &sh.Resource.Name, &sh.Resource.Kind)
	if err != nil {
		return nil, err
	}
	sh.CreatedAt, sh.ExpiresAt = time.UnixMilli(created), time.UnixMilli(expires)
	sh.LastAccess, sh.RevokedAt = fromMs(last), fromMs(revoked)
	sh.HasPassword = sh.passwordHash != ""
	return &sh, nil
}

func (s *Service) list(ctx context.Context, where string, args ...any) ([]Share, error) {
	rows, err := s.db.QueryContext(ctx, selectShare+" "+where+" ORDER BY s.created_at DESC, s.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sh)
	}
	return out, rows.Err()
}

// Resolve devolve a ligazón activa do token, co recurso tal como o ve
// quen a creou (ruta no disco e permisos actuais). Calquera outro caso:
// ErrNotFound.
func (s *Service) Resolve(ctx context.Context, token string) (*Share, error) {
	if len(token) != 22 {
		return nil, ErrNotFound
	}
	sh, err := scanShare(s.db.QueryRowContext(ctx, selectShare+` WHERE s.token_hash = ?`, hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !sh.Active(s.now()) {
		return nil, ErrNotFound
	}
	// Quen a creou, desactivado, caducado ou sen escritura no recurso: a
	// ligazón deixa de funcionar.
	res, err := s.writable(ctx, sh.CreatedBy, sh.Resource.ID)
	if errors.Is(err, pairing.ErrUnauthorized) || (err == nil && res == nil) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sh.Resource = *res
	return sh, nil
}

// CheckPassword comproba o contrasinal dunha ligazón.
func (s *Service) CheckPassword(sh *Share, password string) bool {
	return sh.passwordHash == "" || accounts.VerifyPassword(sh.passwordHash, password)
}

// Download anota unha descarga e anota o acceso. Se a ligazón xa esgotou as
// descargas (outra petición á vez), ErrNotFound.
func (s *Service) Download(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE shares SET downloads = downloads + 1, last_access = ?
		WHERE id = ? AND revoked_at IS NULL AND (max_downloads IS NULL OR downloads < max_downloads)`, ms(s.now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Seen anota un acceso sen descarga (a páxina da ligazón).
func (s *Service) Seen(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE shares SET last_access = ? WHERE id = ?`, ms(s.now()), id)
	return err
}

// ByUser son as ligazóns creadas por user (as máis novas primeiro).
func (s *Service) ByUser(ctx context.Context, user string) ([]Share, error) {
	return s.list(ctx, `WHERE u.name = ?`, user)
}

// All son todas as ligazóns (panel de administración).
func (s *Service) All(ctx context.Context) ([]Share, error) { return s.list(ctx, "") }

// Revoke revoga a ligazón id. Con user, só se é súa; user "" (administrador),
// calquera.
func (s *Service) Revoke(ctx context.Context, id int64, user string) error {
	q := `UPDATE shares SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`
	args := []any{ms(s.now()), id}
	if user != "" {
		q += ` AND created_by = (SELECT id FROM users WHERE name = ?)`
		args = append(args, user)
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Purge borra as ligazóns caducadas ou revogadas hai máis de keep (as
// recentes quedan para que os usuarios vexan que caducaron).
func (s *Service) Purge(ctx context.Context, keep time.Duration) (int64, error) {
	limit := ms(s.now().Add(-keep))
	res, err := s.db.ExecContext(ctx, `DELETE FROM shares WHERE expires_at < ? OR revoked_at < ?`, limit, limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
