package pairing

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lindae-coop/syncply/internal/brand"
	"github.com/lindae-coop/syncply/internal/totp"
	"github.com/lindae-coop/syncply/internal/webcore"
)

// PasswordChecker comproba as credenciais dun usuario (SFTPGo). otp é o
// segundo factor propio de SFTPGo, se o usuario o ten activado.
type PasswordChecker interface {
	CheckPassword(ctx context.Context, user, password, otp string) error
}

// WebOptions configura a web na que o usuario ve o seu código de vinculación.
type WebOptions struct {
	// Ligazóns de descarga do cliente.
	Downloads []Download `json:"downloads"`
	// URL base coa que os clientes chegan a pairsrv (a do proxy); vai no
	// texto de vinculación. Obrigatoria; https agás en desenvolvemento.
	PublicURL string `json:"publicURL"`
	// URL pública do WebClient de SFTPGo (p. ex.
	// https://ficheiros.example.org/web/client), para a ligazón «Os meus
	// ficheiros». Opcional; se falta, a variable SYNCPLY_FILES_URL; se
	// tampouco está, non se mostra a ligazón.
	FilesURL string `json:"filesURL,omitempty"`
}

func (o *WebOptions) validate() error {
	if o.PublicURL == "" {
		return errors.New("web.publicURL: falta (p. ex. https://nube.example.org)")
	}
	if err := CheckPublicURL(o.PublicURL); err != nil {
		return fmt.Errorf("web.publicURL %q: %w", o.PublicURL, err)
	}
	o.PublicURL = strings.TrimRight(o.PublicURL, "/")
	if o.FilesURL == "" {
		o.FilesURL = os.Getenv("SYNCPLY_FILES_URL")
	}
	if o.FilesURL != "" {
		if err := CheckPublicURL(o.FilesURL); err != nil {
			return fmt.Errorf("web.filesURL %q: %w", o.FilesURL, err)
		}
	}
	return nil
}

// linkText xera o texto de vinculación do usuario.
func (w *Web) linkText(user string) string {
	return LinkData{URL: w.opts.PublicURL, User: user, Server: w.svc.ServerID()}.Encode()
}

type Download struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

const (
	sessionCookie   = "pairsrv_session"
	sessionIdle     = 15 * time.Minute
	loginMaxFails   = 5
	loginLockFor    = 5 * time.Minute
	maxLoginField   = 256
	refreshMinDelay = 2 * time.Second
)

//go:embed templates/*.html
var templatesFS embed.FS

// Plantillas propias sobre o deseño común de webcore.
var webTmpl = webcore.MustParseTemplates(templatesFS, template.FuncMap{
	"sftpgoVersion": func() string { return SFTPGoVersion },
}, "templates/*.html")

//go:embed static/copy.js
var copyJS []byte

// SFTPGoVersion é a versión de SFTPGo coa que se proba e desprega pairsrv
// (imaxe de compose.yaml e deploy/compose.yaml; esquema que le
// internal/sftpgo). O pé das webs ligará ao código fonte desta versión,
// como pide o NOTICE de SFTPGo: cambiala ao cambiar de versión.
const SFTPGoVersion = "v2.7.6"

// Web é a páxina do servidor na que o usuario, identificado co seu usuario e
// contrasinal de SFTPGo, ve o código de vinculación (cambia cada 30 s), o
// texto de vinculación, os recursos que se lle ofrecen, os seus equipos e a
// descarga do cliente.
//
// Seguridade: sesión en memoria con cookie HttpOnly, SameSite=Strict e
// Secure (agás en desenvolvemento); comprobación de Origin/Sec-Fetch-Site
// nos POST; CSP que só permite o script propio do botón Copiar (a páxina
// funciona sen el); Cache-Control: no-store (a páxina leva o código);
// bloqueo temporal tras varios contrasinais incorrectos para o mesmo usuario.
type Web struct {
	svc  *Service
	auth PasswordChecker
	opts WebOptions
	now  func() time.Time

	admin AdminBackend         // nil: sen panel de administración
	files func(*http.ServeMux) // web de ficheiros (rexistra as súas rutas); nil: sen ela

	users  *webcore.Sessions[string] // nome do usuario
	admins *webcore.Sessions[*adminSession]
	fails  *webcore.Throttle // claves: usuario, ou adminLoginLabel+administrador
}

func NewWeb(svc *Service, auth PasswordChecker, opts WebOptions) (*Web, error) {
	if err := opts.validate(); err != nil {
		return nil, err
	}
	w := &Web{svc: svc, auth: auth, opts: opts, now: time.Now}
	now := func() time.Time { return w.now() } // as probas cambian w.now
	w.users = webcore.NewSessions[string](sessionCookie, "/", sessionIdle, now)
	w.admins = webcore.NewSessions[*adminSession](adminCookie, adminPath, sessionIdle, now)
	w.admins.Valid = func(s *adminSession, now time.Time) bool {
		exp := s.api.Expires()
		return exp.IsZero() || !now.After(exp)
	}
	w.fails = webcore.NewThrottle(loginMaxFails, loginLockFor, now)
	return w, nil
}

// EnableFiles engade a web de ficheiros (webfiles.Web.Register), que usa a
// mesma sesión (Sessions). A ligazón «Os meus ficheiros» leva a ela no canto
// de a web.filesURL. Hai que chamala antes de Handler.
func (w *Web) EnableFiles(register func(*http.ServeMux)) { w.files = register }

// Sessions son as sesións dos usuarios (para as webs que se engaden).
func (w *Web) Sessions() *webcore.Sessions[string] { return w.users }

// EnableAdmin activa o panel de administración en /admin/. Hai que chamala
// antes de Handler.
func (w *Web) EnableAdmin(b AdminBackend) { w.admin = b }

func (w *Web) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", w.handleRoot)
	mux.HandleFunc("GET /vincular", w.handleVincular)
	mux.HandleFunc("GET /equipos", w.handleEquipos)
	// Ligazóns gardadas do WebClient de SFTPGo (o dominio da nube serve
	// agora pairsrv).
	mux.HandleFunc("GET /web/", func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
	})
	mux.HandleFunc("POST /login", w.handleLogin)
	mux.HandleFunc("POST /logout", w.handleLogout)
	mux.HandleFunc("POST /devices/revoke", w.handleRevoke)
	mux.HandleFunc("GET /static/copy.js", func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		rw.Write(copyJS)
	})
	if w.admin != nil {
		w.adminHandler(mux)
	}
	if w.files != nil {
		w.files(mux)
	}
	brand.Register(mux)
	return webcore.Guard(mux)
}

type pageData struct {
	Tab       string // barra común: "vincular" ou "equipos"
	User      string
	Error     string
	Code      *Code
	CodeLeft  int // segundos ata o seguinte código
	CodeShare int // porcentaxe de tempo restante (0-100)
	Account   *Account
	Downloads []Download
	LinkText  string // texto de vinculación para pegar no cliente
	Flash     string
	FlashOK   bool
	FilesURL  string      // web de ficheiros (propia ou o WebClient de SFTPGo)
	FilesWeb  bool        // a web de ficheiros é a propia
	Revoke    *DeviceInfo // equipo que se vai revogar (páxina de confirmación)
	AdminLink bool        // hai panel de administración
}

// handleRoot: sen sesión, o formulario de entrada; con sesión, a primeira
// sección (ficheiros se hai web de ficheiros; se non, vincular).
func (w *Web) handleRoot(rw http.ResponseWriter, r *http.Request) {
	if w.sessionUser(r) == "" {
		w.render(rw, http.StatusOK, "login", &pageData{})
		return
	}
	if w.files != nil {
		http.Redirect(rw, r, "/ficheiros/", http.StatusSeeOther)
		return
	}
	http.Redirect(rw, r, "/vincular", http.StatusSeeOther)
}

// userPage comproba a sesión: sen ela, ou se o usuario xa non ten acceso,
// envía á entrada e devolve "".
func (w *Web) userPage(rw http.ResponseWriter, r *http.Request, err error, user string) bool {
	if errors.Is(err, ErrUnauthorized) {
		// O usuario xa non ten acceso (desactivado entre tanto).
		w.dropSession(rw, r)
		w.render(rw, http.StatusOK, "login", &pageData{Error: "A túa conta non ten acceso."})
		return false
	}
	if err != nil {
		log.Printf("web: %s: %v", user, err)
		w.render(rw, http.StatusInternalServerError, "login", &pageData{Error: "Erro interno; proba de novo."})
		return false
	}
	return true
}

// handleVincular: descarga, texto de vinculación e código (a páxina
// recárgase cando cambia o código).
func (w *Web) handleVincular(rw http.ResponseWriter, r *http.Request) {
	user := w.sessionUser(r)
	if user == "" {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	code, err := w.svc.PairingCode(r.Context(), user)
	if !w.userPage(rw, r, err, user) {
		return
	}
	left := max(code.Until.Sub(w.now()), refreshMinDelay)
	flash, flashOK := w.users.TakeFlash(r)
	w.render(rw, http.StatusOK, "vincular", &pageData{
		Tab:       "vincular",
		Flash:     flash,
		FlashOK:   flashOK,
		User:      user,
		Code:      code,
		CodeLeft:  int((left + time.Second - 1) / time.Second),
		CodeShare: min(100, int(100*left/totp.Step)),
		Downloads: w.opts.Downloads,
		LinkText:  w.linkText(user),
	})
}

// handleEquipos: recursos que se sincronizan e equipos vinculados.
func (w *Web) handleEquipos(rw http.ResponseWriter, r *http.Request) {
	user := w.sessionUser(r)
	if user == "" {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	acc, err := w.svc.Account(r.Context(), user)
	if !w.userPage(rw, r, err, user) {
		return
	}
	flash, flashOK := w.users.TakeFlash(r)
	w.render(rw, http.StatusOK, "equipos", &pageData{
		Tab:      "equipos",
		Flash:    flash,
		FlashOK:  flashOK,
		User:     user,
		Account:  acc,
		FilesURL: w.opts.FilesURL,
	})
}

func (w *Web) handleLogin(rw http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
	user := strings.TrimSpace(r.PostFormValue("user"))
	pass := r.PostFormValue("password")
	if user == "" || pass == "" || len(user) > maxLoginField || len(pass) > maxLoginField {
		w.render(rw, http.StatusBadRequest, "login", &pageData{User: user, Error: "Indica usuario e contrasinal."})
		return
	}
	if w.fails.Locked(user) {
		w.render(rw, http.StatusTooManyRequests, "login", &pageData{User: user, Error: ErrLocked.Error() + "."})
		return
	}
	err := w.auth.CheckPassword(r.Context(), user, pass, "")
	if errors.Is(err, ErrBadLogin) {
		w.fails.Failed(user)
		log.Printf("web: acceso rexeitado para %q", user)
		w.render(rw, http.StatusUnauthorized, "login", &pageData{User: user,
			Error: "Usuario ou contrasinal incorrecto."})
		return
	}
	if err != nil {
		log.Printf("web: login %q: %v", user, err)
		w.render(rw, http.StatusBadGateway, "login", &pageData{User: user, Error: "Non se puido comprobar o contrasinal; proba de novo."})
		return
	}
	if err := w.users.Start(rw, user); err != nil {
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	w.fails.Reset(user)
	log.Printf("web: sesión iniciada por %q", user)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// handleRevoke revoga un equipo do usuario da sesión. Sen confirm=1 mostra
// a páxina de confirmación (sen recarga automática, a diferenza da
// principal). Non pide código de vinculación: o usuario xa entrou co seu
// contrasinal de SFTPGo.
func (w *Web) handleRevoke(rw http.ResponseWriter, r *http.Request) {
	user := w.sessionUser(r)
	if user == "" {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
	id := strings.TrimSpace(r.PostFormValue("device"))
	ctx := r.Context()
	devs, err := w.svc.ListDevices(ctx, &Caller{User: user})
	if err != nil {
		log.Printf("web: %s: %v", user, err)
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	i := slices.IndexFunc(devs, func(d DeviceInfo) bool { return d.ID == id })
	if i < 0 {
		w.setFlash(r, true, "Ese equipo xa non está vinculado á túa conta.")
		http.Redirect(rw, r, "/equipos", http.StatusSeeOther)
		return
	}
	if r.PostFormValue("confirm") != "1" {
		w.render(rw, http.StatusOK, "revoke", &pageData{Tab: "equipos", User: user, Revoke: &devs[i]})
		return
	}
	switch err := w.svc.RevokeByUser(ctx, user, id); {
	case err == nil:
		log.Printf("web: %s revogou o equipo %q (%s)", user, devs[i].Name, id)
		w.setFlash(r, true, "Revogado o equipo «"+devs[i].Name+"»: xa non pode sincronizar.")
	case errors.Is(err, ErrNotFound):
		w.setFlash(r, true, "Ese equipo xa non está vinculado á túa conta.")
	case errors.Is(err, ErrUnauthorized):
		w.dropSession(rw, r)
	default:
		log.Printf("web: %s: revogar %s: %v", user, id, err)
		w.setFlash(r, false, "Non se puido revogar o equipo; proba de novo.")
	}
	http.Redirect(rw, r, "/equipos", http.StatusSeeOther)
}

func (w *Web) setFlash(r *http.Request, ok bool, msg string) { w.users.SetFlash(r, ok, msg) }

func (w *Web) handleLogout(rw http.ResponseWriter, r *http.Request) {
	w.dropSession(rw, r)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// sessionUser devolve o usuario da sesión (renovando a caducidade) ou "".
func (w *Web) sessionUser(r *http.Request) string {
	user, _ := w.users.Get(r)
	return user
}

func (w *Web) dropSession(rw http.ResponseWriter, r *http.Request) { w.users.Drop(rw, r) }

func (w *Web) render(rw http.ResponseWriter, code int, name string, d any) {
	if p, ok := d.(*pageData); ok {
		p.AdminLink = w.admin != nil
		if w.files != nil && p.User != "" {
			p.FilesURL, p.FilesWeb = "/ficheiros/", true
		}
	}
	webTmpl.Render(rw, code, name, d)
}
