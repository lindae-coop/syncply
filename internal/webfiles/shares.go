package webfiles

// Ligazóns públicas (internal/shares):
//   - /p/<token>: a páxina pública (sen sesión). Ficheiro: datos, descarga e
//     previsualización (só se a ligazón non ten máximo de descargas, para
//     que ver non gaste unha). Carpeta: listaxe de só lectura, descarga de
//     cada ficheiro e da carpeta en zip (con límite de tamaño e unha á vez
//     por ligazón).
//   - «Compartir» (?accion=compartir) na páxina dun ficheiro ou carpeta e
//     /ficheiros/ligazons (as do usuario, para revogalas).
//   - /admin/ligazons: todas, e os límites (internal/pairing pon a sesión).
//
// Seguridade: é a única parte anónima da web. Token descoñecido ou xa non
// válido → o mesmo 404; intentos limitados por IP (tokens e contrasinais) e
// por ligazón (contrasinais); X-Robots-Tag: noindex; o contido, coas
// mesmas regras ca a web de ficheiros (raw, download).

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/files"
	"github.com/lindae-coop/syncply/internal/files/view"
	"github.com/lindae-coop/syncply/internal/shares"
	"github.com/lindae-coop/syncply/internal/webcore"
)

// AdminAuth é a sesión do panel de administración (pairing.Web).
type AdminAuth interface {
	AdminName(r *http.Request) string
	AdminNav(current string) []webcore.NavLink
	AdminSetFlash(r *http.Request, ok bool, msg string)
	AdminTakeFlash(r *http.Request) (string, bool)
}

const (
	sharePrefix     = "/p/"
	userSharesPath  = Prefix + "ligazons"
	AdminSharesPath = "/admin/ligazons"
	shareCookie     = "syncply_ligazon"
)

// shareWeb é o estado da parte pública.
type shareWeb struct {
	unlocked *webcore.Sessions[int64] // ligazóns con contrasinal xa aberto
	ipFails  *webcore.Throttle        // tokens descoñecidos e contrasinais, por IP
	pwFails  *webcore.Throttle        // contrasinais, por ligazón

	mu   sync.Mutex
	zips map[int64]bool // ligazóns cun zip en curso
}

func newShareWeb() *shareWeb {
	return &shareWeb{
		unlocked: webcore.NewSessions[int64](shareCookie, sharePrefix, time.Hour, time.Now),
		ipFails:  webcore.NewThrottle(20, 15*time.Minute, time.Now),
		pwFails:  webcore.NewThrottle(10, 15*time.Minute, time.Now),
		zips:     map[int64]bool{},
	}
}

func (w *Web) registerShares(mux *http.ServeMux) {
	w.sw = newShareWeb()
	mux.HandleFunc("GET "+sharePrefix+"{token}", w.publicGet)
	mux.HandleFunc("GET "+sharePrefix+"{token}/{path...}", w.publicGet)
	mux.HandleFunc("POST "+sharePrefix+"{token}", w.publicUnlock)
	mux.HandleFunc("GET "+userSharesPath, w.userShares)
	mux.HandleFunc("POST "+userSharesPath, w.userRevoke)
	if w.opts.Admin != nil {
		mux.HandleFunc("GET "+AdminSharesPath, w.adminShares)
		mux.HandleFunc("POST "+AdminSharesPath, w.adminSharesPost)
	}
}

// clientIP: detrás do proxy (Caddy), o último enderezo de X-Forwarded-For
// é o que viu o proxy (os anteriores pódeos poñer o cliente).
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// publicURL: enderezo da ligazón tal como a ven os demais.
func publicURL(r *http.Request, token string) string {
	scheme := "https"
	if webcore.DevMode() && r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	return scheme + "://" + r.Host + sharePrefix + token
}

type publicPage struct {
	Title    string
	Error    string
	Token    string // URL base: /p/<token>
	Share    *shares.Share
	Password bool // pedir o contrasinal
	File     *fileData
	Crumbs   []crumb
	Entries  []entryRow
	Up       string
	Dir      string // ruta dentro da ligazón
}

func publicHeaders(rw http.ResponseWriter) {
	rw.Header().Set("X-Robots-Tag", "noindex, nofollow")
}

func (w *Web) publicNotFound(rw http.ResponseWriter, r *http.Request) {
	tmpl.Render(rw, http.StatusNotFound, "publica_erro", &publicPage{Error: "Esta ligazón non existe, caducou ou xa non se pode usar."})
}

// resolve devolve a ligazón do token (contando os fallos por IP) ou nil
// tras responder.
func (w *Web) resolve(rw http.ResponseWriter, r *http.Request) *shares.Share {
	publicHeaders(rw)
	ip := clientIP(r)
	if w.sw.ipFails.Locked(ip) {
		tmpl.Render(rw, http.StatusTooManyRequests, "publica_erro", &publicPage{Error: "Demasiados intentos. Proba de novo dentro dun anaco."})
		return nil
	}
	sh, err := w.opts.Shares.Resolve(r.Context(), r.PathValue("token"))
	if errors.Is(err, shares.ErrNotFound) {
		w.sw.ipFails.Failed(ip)
		w.publicNotFound(rw, r)
		return nil
	}
	if err != nil {
		log.Printf("ligazóns: %v", err)
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return nil
	}
	return sh
}

func (w *Web) unlockedFor(r *http.Request, sh *shares.Share) bool {
	if !sh.HasPassword {
		return true
	}
	id, ok := w.sw.unlocked.Get(r)
	return ok && id == sh.ID
}

func shareRes(sh *shares.Share) files.Resource {
	// Só lectura: a ligazón nunca escribe.
	return files.Resource{SyncthingID: sh.Resource.SyncthingID, Path: sh.Resource.Path}
}

// shareLink: URL de rel (dentro da ligazón) en /p/<token>/…
func shareLink(token, rel string, dir bool) string {
	u := sharePrefix + token
	if rel == "" {
		return u
	}
	for _, c := range strings.Split(rel, "/") {
		u += "/" + url.PathEscape(c)
	}
	if dir {
		u += "/"
	}
	return u
}

func (w *Web) publicGet(rw http.ResponseWriter, r *http.Request) {
	sh := w.resolve(rw, r)
	if sh == nil {
		return
	}
	token := r.PathValue("token")
	p := &publicPage{Title: sh.Name(), Token: sharePrefix + token, Share: sh}
	if !w.unlockedFor(r, sh) {
		p.Password = true
		tmpl.Render(rw, http.StatusOK, "publica", p)
		return
	}
	sub, err := files.CleanPath(r.PathValue("path"))
	if err != nil || (!sh.Dir && sub != "") {
		w.publicNotFound(rw, r)
		return
	}
	rel := path.Join(sh.Path, sub)
	fr := shareRes(sh)
	fi, err := w.files.Stat(fr, rel)
	if err != nil || (sub == "" && fi.IsDir() != sh.Dir) {
		w.publicNotFound(rw, r)
		return
	}
	q := r.URL.Query()
	ctx := r.Context()
	if !fi.IsDir() {
		switch {
		case q.Has("descargar"):
			if err := w.opts.Shares.Download(ctx, sh.ID); err != nil {
				w.publicNotFound(rw, r)
				return
			}
			log.Printf("ligazóns: %d: descarga %s/%s (%s)", sh.ID, sh.Resource.SyncthingID, rel, clientIP(r))
			w.download(rw, r, fr, rel)
		case q.Has("bruto") && sh.MaxDownloads == 0:
			w.raw(rw, r, fr, rel)
		case sub != "":
			// Ficheiro dentro dunha carpeta compartida: descarga.
			http.Redirect(rw, r, shareLink(token, sub, false)+"?descargar=1", http.StatusSeeOther)
		default:
			w.opts.Shares.Seen(ctx, sh.ID)
			p.File = &fileData{Name: path.Base(rel), Size: fi.Size(), ModTime: fi.ModTime(), Act: p.Token}
			if sh.MaxDownloads == 0 {
				w.fillPreview(p.File, fr, rel, q.Has("fonte"))
			} else {
				p.File.Note = "Esta ligazón ten un número limitado de descargas: descarga o ficheiro para abrilo."
			}
			rw.Header().Set("Content-Security-Policy", filePageCSP)
			tmpl.Render(rw, http.StatusOK, "publica", p)
		}
		return
	}
	// Carpeta: con "/" final (agás a raíz da ligazón, /p/<token>).
	if want := shareLink(token, sub, true); sub != "" && r.URL.Path != unescaped(want) {
		http.Redirect(rw, r, want, http.StatusMovedPermanently)
		return
	}
	if q.Get("zip") == "1" {
		w.publicZip(rw, r, sh, fr, rel, sub)
		return
	}
	entries, err := w.files.List(fr, rel)
	if err != nil {
		w.publicNotFound(rw, r)
		return
	}
	w.opts.Shares.Seen(ctx, sh.ID)
	p.Dir = sub
	p.Crumbs = append(p.Crumbs, crumb{sh.Name(), p.Token})
	if sub != "" {
		parts := strings.Split(sub, "/")
		for i := range parts {
			p.Crumbs = append(p.Crumbs, crumb{parts[i], shareLink(token, strings.Join(parts[:i+1], "/"), true)})
		}
		p.Up = p.Crumbs[len(p.Crumbs)-2].URL
		p.Title = parts[len(parts)-1]
	}
	for _, e := range entries {
		ep := path.Join(sub, e.Name)
		row := entryRow{Entry: e, URL: shareLink(token, ep, e.Dir), Path: ep}
		if !e.Dir {
			row.URL += "?descargar=1"
		}
		p.Entries = append(p.Entries, row)
	}
	tmpl.Render(rw, http.StatusOK, "publica", p)
}

// fillPreview completa a previsualización dunha páxina de ficheiro (sen
// edición).
func (w *Web) fillPreview(fd *fileData, fr files.Resource, rel string, source bool) {
	t := view.Lookup(rel)
	fd.Kind = kindNames[t.Kind]
	inert(fd, t)
	if t.Kind != view.Text {
		return
	}
	b, _, err := w.files.ReadAll(fr, rel, view.MaxText)
	switch {
	case errors.Is(err, files.ErrTooBig):
		fd.Kind, fd.Note = "", "É demasiado grande para velo aquí: descárgao para abrilo."
	case err != nil || !view.TextOK(b):
		fd.Kind = ""
	default:
		fd.Text = view.ForEditor(b)
		// Nas ligazóns públicas só se ve este ficheiro: as ligazóns e
		// imaxes relativas quedan como texto.
		w.markdown(fd, t, b, fd.Act, fd.Act+"?fonte=1", source, nil)
	}
}

func (w *Web) publicZip(rw http.ResponseWriter, r *http.Request, sh *shares.Share, fr files.Resource, rel, sub string) {
	st, err := w.opts.Shares.Settings(r.Context())
	if err != nil {
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	limit := st.MaxZipMB << 20
	if size, err := w.files.DirSize(fr, rel, limit); err != nil {
		w.publicNotFound(rw, r)
		return
	} else if size > limit {
		tmpl.Render(rw, http.StatusRequestEntityTooLarge, "publica_erro", &publicPage{
			Error: fmt.Sprintf("Esta carpeta é demasiado grande para descargala enteira (máximo %s): descarga os ficheiros un a un.", humanSize(limit))})
		return
	}
	w.sw.mu.Lock()
	busy := w.sw.zips[sh.ID]
	if !busy {
		w.sw.zips[sh.ID] = true
	}
	w.sw.mu.Unlock()
	if busy {
		tmpl.Render(rw, http.StatusTooManyRequests, "publica_erro", &publicPage{Error: "Xa hai unha descarga desta carpeta en curso. Proba cando remate."})
		return
	}
	defer func() {
		w.sw.mu.Lock()
		delete(w.sw.zips, sh.ID)
		w.sw.mu.Unlock()
	}()
	if err := w.opts.Shares.Download(r.Context(), sh.ID); err != nil {
		w.publicNotFound(rw, r)
		return
	}
	name := sh.Name()
	if sub != "" {
		name = path.Base(sub)
	}
	log.Printf("ligazóns: %d: zip %s/%s (%s)", sh.ID, sh.Resource.SyncthingID, rel, clientIP(r))
	extend(rw)
	rw.Header().Set("Content-Type", "application/zip")
	rw.Header().Set("Content-Disposition", attachment(name+".zip"))
	if err := w.files.Zip(r.Context(), fr, rel, name, rw); err != nil {
		log.Printf("ligazóns: %d: zip: %v", sh.ID, err)
	}
}

// publicUnlock comproba o contrasinal dunha ligazón.
func (w *Web) publicUnlock(rw http.ResponseWriter, r *http.Request) {
	sh := w.resolve(rw, r)
	if sh == nil {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4<<10)
	pass := r.PostFormValue("password")
	ip, key := clientIP(r), strconv.FormatInt(sh.ID, 10)
	p := &publicPage{Title: sh.Name(), Token: sharePrefix + r.PathValue("token"), Share: sh, Password: true}
	if w.sw.ipFails.Locked(ip) || w.sw.pwFails.Locked(key) {
		p.Error = "Demasiados intentos. Proba de novo dentro dun anaco."
		tmpl.Render(rw, http.StatusTooManyRequests, "publica", p)
		return
	}
	if !w.opts.Shares.CheckPassword(sh, pass) {
		w.sw.ipFails.Failed(ip)
		w.sw.pwFails.Failed(key)
		log.Printf("ligazóns: %d: contrasinal incorrecto (%s)", sh.ID, ip)
		p.Error = "Contrasinal incorrecto."
		tmpl.Render(rw, http.StatusUnauthorized, "publica", p)
		return
	}
	if err := w.sw.unlocked.Start(rw, sh.ID); err != nil {
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	http.Redirect(rw, r, p.Token, http.StatusSeeOther)
}

// --- Usuarios ---

// shareForm son os datos do formulario «Compartir» (páxina do ficheiro ou
// carpeta).
type shareForm struct {
	MaxDays, Days int
}

func (w *Web) shareForm(r *http.Request, res *accounts.Resource) *shareForm {
	if w.opts.Shares == nil || !res.Write {
		return nil
	}
	st, err := w.opts.Shares.Settings(r.Context())
	if err != nil {
		log.Printf("ligazóns: %v", err)
		return nil
	}
	return &shareForm{MaxDays: st.MaxDays, Days: min(shares.DefaultDays, st.MaxDays)}
}

type sharesPage struct {
	Tab      string
	FilesWeb bool
	User     string
	Flash    string
	FlashOK  bool
	Error    string
	Admin    string
	AdminNav []webcore.NavLink
	Now      time.Time
	Shares   []shareRow
	Created  *createdShare
	Settings *shares.Settings
}

type shareRow struct {
	shares.Share
	Status string
	URL    string // ver o elemento na web de ficheiros
}

type createdShare struct {
	URL, Name string
	Dir       bool
	ExpiresAt time.Time
	Password  bool
	MaxDl     int
}

// share crea unha ligazón para rel e mostra o enderezo (a única vez).
func (w *Web) share(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	fr := fres(res)
	fi, err := w.files.Stat(fr, rel)
	back := link(res.ID, rel, false) + "?ver=1"
	if err == nil && fi.IsDir() {
		back = link(res.ID, rel, true)
	}
	fail := func(msg string) {
		w.sessions.SetFlash(r, false, msg)
		http.Redirect(rw, r, back, http.StatusSeeOther)
	}
	if w.opts.Shares == nil {
		http.Error(rw, "acción descoñecida", http.StatusBadRequest)
		return
	}
	if err != nil {
		fail(message(err))
		return
	}
	days, _ := strconv.Atoi(r.PostForm.Get("dias"))
	maxDl := 0
	if v := strings.TrimSpace(r.PostForm.Get("descargas")); v != "" {
		if maxDl, err = strconv.Atoi(v); err != nil || maxDl < 1 {
			fail("O número máximo de descargas ten que ser un número enteiro (ou baleiro, sen límite).")
			return
		}
	}
	n := shares.NewShare{ResourceID: res.ID, Path: rel, Dir: fi.IsDir(), Days: days,
		Password: r.PostForm.Get("contrasinal"), MaxDownloads: maxDl}
	token, err := w.opts.Shares.Create(r.Context(), user, n)
	if err != nil {
		log.Printf("ligazóns: %s: crear %s/%s: %v", user, res.SyncthingID, rel, err)
		msg := "Non se puido crear a ligazón."
		if errors.Is(err, shares.ErrBad) {
			msg = upperFirst(strings.TrimPrefix(err.Error(), shares.ErrBad.Error()+": ")) + "."
		}
		fail(msg)
		return
	}
	log.Printf("ligazóns: %s: creada para %s/%s (%d días)", user, res.SyncthingID, rel, days)
	name := path.Base(rel)
	if rel == "" {
		name = res.Label()
	}
	p := &sharesPage{Tab: "ficheiros", FilesWeb: true, User: user, Created: &createdShare{
		URL: publicURL(r, token), Name: name, Dir: fi.IsDir(), ExpiresAt: time.Now().AddDate(0, 0, days),
		Password: n.Password != "", MaxDl: maxDl}}
	tmpl.Render(rw, http.StatusOK, "ligazon_creada", p)
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func (w *Web) rows(list []shares.Share, now time.Time) []shareRow {
	var out []shareRow
	for _, sh := range list {
		u := link(sh.Resource.ID, sh.Path, sh.Dir)
		if !sh.Dir {
			u += "?ver=1"
		}
		out = append(out, shareRow{Share: sh, Status: sh.Status(now), URL: u})
	}
	return out
}

func (w *Web) userShares(rw http.ResponseWriter, r *http.Request) {
	user, _ := w.user(rw, r)
	if user == "" {
		return
	}
	list, err := w.opts.Shares.ByUser(r.Context(), user)
	if err != nil {
		log.Printf("ligazóns: %s: %v", user, err)
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	p := &sharesPage{Tab: "ficheiros", FilesWeb: true, User: user, Now: now, Shares: w.rows(list, now)}
	p.Flash, p.FlashOK = w.sessions.TakeFlash(r)
	tmpl.Render(rw, http.StatusOK, "ligazons", p)
}

func (w *Web) userRevoke(rw http.ResponseWriter, r *http.Request) {
	user, _ := w.user(rw, r)
	if user == "" {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4<<10)
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err := w.opts.Shares.Revoke(r.Context(), id, user); err != nil {
		w.sessions.SetFlash(r, false, "Non se puido revogar (quizais xa non estaba activa).")
	} else {
		log.Printf("ligazóns: %s: revogada %d", user, id)
		w.sessions.SetFlash(r, true, "Revogada: a ligazón xa non funciona.")
	}
	http.Redirect(rw, r, userSharesPath, http.StatusSeeOther)
}

// --- Administración ---

func (w *Web) adminShares(rw http.ResponseWriter, r *http.Request) {
	admin := w.opts.Admin.AdminName(r)
	if admin == "" {
		http.Redirect(rw, r, "/admin/", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	list, err := w.opts.Shares.All(ctx)
	var st shares.Settings
	if err == nil {
		st, err = w.opts.Shares.Settings(ctx)
	}
	if err != nil {
		log.Printf("ligazóns (admin): %v", err)
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	p := &sharesPage{Admin: admin, AdminNav: w.opts.Admin.AdminNav(AdminSharesPath), Now: now, Shares: w.rows(list, now), Settings: &st}
	p.Flash, p.FlashOK = w.opts.Admin.AdminTakeFlash(r)
	tmpl.Render(rw, http.StatusOK, "admin_ligazons", p)
}

func (w *Web) adminSharesPost(rw http.ResponseWriter, r *http.Request) {
	admin := w.opts.Admin.AdminName(r)
	if admin == "" {
		http.Redirect(rw, r, "/admin/", http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "petición non válida", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	ok, msg := true, ""
	switch {
	case r.PostForm.Has("id"):
		id, _ := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
		if err := w.opts.Shares.Revoke(ctx, id, ""); err != nil {
			ok, msg = false, "Non se puido revogar (quizais xa non estaba activa)."
		} else {
			log.Printf("ligazóns: admin %s: revogada %d", admin, id)
			msg = "Revogada: a ligazón xa non funciona."
		}
	default:
		days, _ := strconv.Atoi(r.PostForm.Get("dias"))
		zip, _ := strconv.ParseInt(r.PostForm.Get("zip"), 10, 64)
		if err := w.opts.Shares.SetSettings(ctx, shares.Settings{MaxDays: days, MaxZipMB: zip}); err != nil {
			ok, msg = false, "Valores non válidos: días entre 1 e 3650 e tamaño do zip en MB (0 ou máis)."
		} else {
			log.Printf("ligazóns: admin %s: límites %d días, zip %d MB", admin, days, zip)
			msg = "Gardados os límites. As ligazóns xa creadas conservan a súa caducidade."
		}
	}
	w.opts.Admin.AdminSetFlash(r, ok, msg)
	http.Redirect(rw, r, AdminSharesPath, http.StatusSeeOther)
}
