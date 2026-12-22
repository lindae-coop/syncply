// Package webfiles é a web de ficheiros dos usuarios (/ficheiros/): ver os
// recursos, navegar polas carpetas, descargar (tamén carpetas en zip),
// subir, crear carpetas, renomear, mover e levar á papeleira. Sen
// JavaScript. As operacións son as de internal/files; a sesión é a da web
// dos usuarios de pairsrv (pairing.Web).
package webfiles

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/files"
	"github.com/lindae-coop/syncply/internal/files/view"
	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/shares"
	"github.com/lindae-coop/syncply/internal/thumbs"
	"github.com/lindae-coop/syncply/internal/webcore"
)

const Prefix = "/ficheiros/"

// Prazo para as subidas e descargas (o servidor corta as demais aos 30 s).
const transferTimeout = 2 * time.Hour

//go:embed templates/*.html
var templatesFS embed.FS

// editorJS: resaltado de sintaxe no editor (mellora progresiva).
//
//go:embed static/editor.js
var editorJS []byte

var tmpl = webcore.MustParseTemplates(templatesFS, template.FuncMap{
	"size": humanSize,
	"add1": func(i int) int { return i + 1 },
	"sub":  func(a, b int) int { return a - b },
	// noURL: unha ligazón sen enlace á web de ficheiros (panel).
	"noURL": func(r shareRow) shareRow { r.URL = ""; return r },
}, "templates/*.html")

// Resources devolve os recursos dun usuario (accounts.Service.UserResources).
type Resources func(ctx context.Context, user string) ([]accounts.Resource, error)

type Options struct {
	// Tamaño máximo dunha petición de subida (todos os ficheiros xuntos).
	MaxUpload int64
	// Caché das miniaturas; nil: sen miniaturas nin vista en grade.
	Thumbs *thumbs.Cache
	// Ligazóns públicas; nil: sen elas.
	Shares *shares.Service
	// Sesión do panel de administración, para /admin/ligazons; nil: sen
	// esa sección.
	Admin AdminAuth
}

type Web struct {
	sessions  *webcore.Sessions[string]
	resources Resources
	files     *files.Service
	opts      Options
	sw        *shareWeb // ligazóns públicas
}

func New(sessions *webcore.Sessions[string], resources Resources, fsvc *files.Service, opts Options) *Web {
	if opts.MaxUpload <= 0 {
		opts.MaxUpload = 4 << 30
	}
	return &Web{sessions: sessions, resources: resources, files: fsvc, opts: opts}
}

// Register engade as rutas ao mux (que xa vai detrás de webcore.Guard).
func (w *Web) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+Prefix+"{$}", w.index)
	mux.HandleFunc("GET /ficheiros", func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, Prefix, http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET "+Prefix+"{id}/{path...}", w.get)
	mux.HandleFunc("POST "+Prefix+"{id}/{path...}", w.post)
	mux.HandleFunc("GET /static/editor.js", func(rw http.ResponseWriter, _ *http.Request) {
		h := rw.Header()
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=3600")
		rw.Write(editorJS)
	})
	if w.opts.Shares != nil {
		w.registerShares(mux)
	}
}

type crumb struct{ Name, URL string }

type entryRow struct {
	files.Entry
	URL   string // ver (carpeta) ou páxina do ficheiro (?ver=1)
	Path  string // ruta relativa no recurso
	Act   string // URL das accións sobre o elemento (e descarga dos ficheiros)
	Thumb string // URL da miniatura, se a pode ter
	// Vector: a miniatura é o propio SVG (pode ser transparente e de
	// calquera proporción: vese enteiro e tapa a icona).
	Vector bool
}

type page struct {
	User     string
	Tab      string // barra común: sempre "ficheiros"
	FilesWeb bool
	Flash    string
	FlashOK  bool
	Error    string

	Resources []accounts.Resource // índice

	Res     *accounts.Resource
	Title   string // nome da carpeta actual
	Dir     string
	DirURL  string
	Crumbs  []crumb
	Entries []entryRow
	Up      string // carpeta pai
	Grid    bool   // vista en grade (con miniaturas)
	Thumbs  bool   // hai miniaturas (pódese cambiar de vista)

	File   *fileData  // páxina dun ficheiro e editor
	Edit   *editData  // editor
	Share  *shareForm // formulario «Compartir» (nil: non se pode)
	Shares bool       // hai ligazóns públicas
}

// link: URL de rel no recurso id; as carpetas acaban en "/".
func link(id int64, rel string, dir bool) string {
	var b strings.Builder
	b.WriteString(Prefix)
	b.WriteString(strconv.FormatInt(id, 10))
	b.WriteString("/")
	if rel != "" {
		for i, c := range strings.Split(rel, "/") {
			if i > 0 {
				b.WriteString("/")
			}
			b.WriteString(url.PathEscape(c))
		}
		if dir {
			b.WriteString("/")
		}
	}
	return b.String()
}

// unescaped é a ruta descodificada dunha URL de link.
func unescaped(u string) string {
	p, err := url.PathUnescape(u)
	if err != nil {
		return u
	}
	return p
}

// user devolve o usuario da sesión e os seus recursos; se non hai sesión ou
// xa non ten acceso, redirixe á entrada e devolve "".
func (w *Web) user(rw http.ResponseWriter, r *http.Request) (string, []accounts.Resource) {
	user, ok := w.sessions.Get(r)
	if !ok {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return "", nil
	}
	res, err := w.resources(r.Context(), user)
	if errors.Is(err, pairing.ErrUnauthorized) {
		w.sessions.Drop(rw, r)
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return "", nil
	}
	if err != nil {
		log.Printf("ficheiros: %s: %v", user, err)
		http.Error(rw, "erro interno", http.StatusInternalServerError)
		return "", nil
	}
	return user, res
}

// resource devolve o recurso {id} da petición se é do usuario.
func resource(r *http.Request, list []accounts.Resource) *accounts.Resource {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func fres(r *accounts.Resource) files.Resource {
	return files.Resource{SyncthingID: r.SyncthingID, Path: r.Path, Write: r.Write}
}

func (w *Web) index(rw http.ResponseWriter, r *http.Request) {
	user, list := w.user(rw, r)
	if user == "" {
		return
	}
	p := &page{Tab: "ficheiros", FilesWeb: true, User: user, Resources: list, Shares: w.opts.Shares != nil}
	p.Flash, p.FlashOK = w.sessions.TakeFlash(r)
	tmpl.Render(rw, http.StatusOK, "ficheiros", p)
}

func (w *Web) notFound(rw http.ResponseWriter, user string) {
	tmpl.Render(rw, http.StatusNotFound, "ficheiros", &page{Tab: "ficheiros", FilesWeb: true, User: user, Error: "Non existe ou non tes acceso."})
}

func (w *Web) get(rw http.ResponseWriter, r *http.Request) {
	user, list := w.user(rw, r)
	if user == "" {
		return
	}
	res := resource(r, list)
	if res == nil {
		w.notFound(rw, user)
		return
	}
	rel, err := files.CleanPath(r.PathValue("path"))
	if err != nil {
		w.notFound(rw, user)
		return
	}
	fr := fres(res)
	fi, err := w.files.Stat(fr, rel)
	if err != nil {
		w.notFound(rw, user)
		return
	}
	if !fi.IsDir() {
		q := r.URL.Query()
		switch {
		case q.Has("ver"):
			w.fileView(rw, r, user, res, rel)
		case q.Has("bruto"):
			w.raw(rw, r, fr, rel)
		case q.Has("editar"):
			w.editor(rw, r, user, res, rel)
		case q.Has("miniatura"):
			w.thumb(rw, r, fr, rel)
		default:
			w.download(rw, r, fr, rel)
		}
		return
	}
	// As carpetas, sempre con "/" final. r.URL.Path vén descodificado e
	// link escapa cada compoñente: compárase a forma descodificada (senón,
	// un nome con espazos ou acentos redirixe a si mesmo sen fin).
	if want := link(res.ID, rel, true); r.URL.Path != unescaped(want) {
		http.Redirect(rw, r, want, http.StatusMovedPermanently)
		return
	}
	if r.URL.Query().Get("zip") == "1" {
		w.zip(rw, r, res, rel)
		return
	}
	entries, err := w.files.List(fr, rel)
	if err != nil {
		log.Printf("ficheiros: %s: listar %s/%s: %v", user, res.SyncthingID, rel, err)
		w.notFound(rw, user)
		return
	}
	p := w.newPage(r, user, res, rel, true)
	if len(p.Crumbs) > 1 {
		p.Up = p.Crumbs[len(p.Crumbs)-2].URL
	}
	p.Thumbs = w.opts.Thumbs != nil
	p.Share = w.shareForm(r, res)
	p.Grid = p.Thumbs && gridView(rw, r)
	for _, e := range entries {
		ep := path.Join(rel, e.Name)
		row := entryRow{Entry: e, URL: link(res.ID, ep, e.Dir), Path: ep, Act: link(res.ID, ep, false)}
		if !e.Dir {
			row.URL += "?ver=1"
			if t := view.Lookup(e.Name); p.Thumbs && t.Attachment && t.Kind == view.Image && e.Size <= view.MaxInert {
				// SVG: o propio ficheiro (vectorial) nun <img>.
				row.Thumb, row.Vector = row.Act+"?bruto=1", true
			} else if p.Thumbs && thumbs.Supported(e.Name) {
				row.Thumb = row.Act + "?miniatura=1"
			}
		}
		p.Entries = append(p.Entries, row)
	}
	tmpl.Render(rw, http.StatusOK, "carpeta", p)
}

// newPage prepara unha páxina do recurso res na ruta rel (carpeta se dir;
// se non, ficheiro) coa ruta de navegación e a mensaxe pendente.
func (w *Web) newPage(r *http.Request, user string, res *accounts.Resource, rel string, dir bool) *page {
	p := &page{Tab: "ficheiros", FilesWeb: true, User: user, Res: res}
	p.Flash, p.FlashOK = w.sessions.TakeFlash(r)
	p.Crumbs = append(p.Crumbs, crumb{res.Label(), link(res.ID, "", true)})
	if rel != "" {
		parts := strings.Split(rel, "/")
		for i := range parts {
			last := i == len(parts)-1
			p.Crumbs = append(p.Crumbs, crumb{parts[i], link(res.ID, strings.Join(parts[:i+1], "/"), dir || !last)})
		}
	}
	p.Title = p.Crumbs[len(p.Crumbs)-1].Name
	if dir {
		p.Dir, p.DirURL = rel, link(res.ID, rel, true)
	} else {
		p.Dir = path.Dir("/" + rel)[1:]
		p.DirURL = link(res.ID, p.Dir, true)
	}
	return p
}

// extend amplía os prazos de lectura e escritura da conexión para unha
// transferencia longa.
func extend(rw http.ResponseWriter) {
	rc := http.NewResponseController(rw)
	deadline := time.Now().Add(transferTimeout)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

func attachment(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func (w *Web) download(rw http.ResponseWriter, r *http.Request, fr files.Resource, rel string) {
	f, fi, err := w.files.Open(fr, rel)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	defer f.Close()
	extend(rw)
	h := rw.Header()
	// Sempre como descarga e sen interpretar o tipo: o contido é dos
	// usuarios (a vista previa, cando exista, terá as súas propias regras).
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", attachment(path.Base(rel)))
	http.ServeContent(rw, r, "", fi.ModTime(), f)
}

func (w *Web) zip(rw http.ResponseWriter, r *http.Request, res *accounts.Resource, rel string) {
	name := res.Name
	if rel != "" {
		name = path.Base(rel)
	}
	extend(rw)
	rw.Header().Set("Content-Type", "application/zip")
	rw.Header().Set("Content-Disposition", attachment(name+".zip"))
	if err := w.files.Zip(r.Context(), fres(res), rel, name, rw); err != nil {
		// As cabeceiras xa saíron: o zip queda incompleto e o navegador
		// marca a descarga como fallida.
		log.Printf("ficheiros: zip %s/%s: %v", res.SyncthingID, rel, err)
	}
}

// message traduce un erro de files a unha mensaxe para o usuario.
func message(err error) string {
	switch {
	case errors.Is(err, files.ErrBadName):
		return "Nome non válido (" + strings.TrimPrefix(strings.TrimPrefix(err.Error(), files.ErrBadName.Error()), ": ") + ")."
	case errors.Is(err, files.ErrExists):
		return "Xa existe un elemento con ese nome."
	case errors.Is(err, files.ErrNotFound):
		return "Non existe (quizais o cambiou alguén noutro equipo)."
	case errors.Is(err, files.ErrNotDir):
		return "O destino non é unha carpeta."
	case errors.Is(err, files.ErrReadOnly):
		return "Só tes permiso de lectura neste recurso."
	case errors.Is(err, files.ErrChanged):
		return "Cambiou mentres tanto (quizais noutro equipo)."
	case errors.Is(err, files.ErrTooBig):
		return "É demasiado grande."
	}
	return "Non se puido facer; proba de novo."
}

func (w *Web) post(rw http.ResponseWriter, r *http.Request) {
	user, list := w.user(rw, r)
	if user == "" {
		return
	}
	res := resource(r, list)
	rel, err := files.CleanPath(r.PathValue("path"))
	if res == nil || err != nil {
		w.notFound(rw, user)
		return
	}
	fr := fres(res)
	back := link(res.ID, path.Dir("/" + rel)[1:], true) // carpeta que contén rel
	accion := r.URL.Query().Get("accion")
	if accion == "subir" {
		w.upload(rw, r, user, res, rel)
		return
	}
	limit := int64(64 << 10)
	if accion == "gardar" {
		// Texto do editor: ata MaxText, que codificado no formulario
		// (CRLF, %XX) pode ocupar bastante máis.
		limit += 4 * view.MaxText
	}
	r.Body = http.MaxBytesReader(rw, r.Body, limit)
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "petición non válida", http.StatusBadRequest)
		return
	}
	var msg string
	switch accion {
	case "gardar":
		w.save(rw, r, user, res, rel)
		return
	case "texto":
		w.newText(rw, r, user, res, rel)
		return
	case "compartir":
		w.share(rw, r, user, res, rel)
		return
	case "carpeta":
		name := strings.TrimSpace(r.PostForm.Get("nome"))
		back = link(res.ID, rel, true)
		if err = w.files.Mkdir(fr, rel, name); err == nil {
			msg = "Creada a carpeta «" + name + "»."
		}
	case "renomear":
		name := strings.TrimSpace(r.PostForm.Get("nome"))
		if err = w.files.Rename(fr, rel, name); err == nil {
			msg = "Renomeado a «" + name + "»."
		}
	case "mover":
		dest := strings.TrimSpace(r.PostForm.Get("destino"))
		if err = w.files.Move(fr, rel, dest); err == nil {
			msg = "Movido a «/" + strings.Trim(dest, "/") + "»."
		}
	case "borrar":
		if _, err = w.files.Trash(fr, rel); err == nil {
			msg = "«" + path.Base(rel) + "» está na papeleira do recurso."
		}
	default:
		http.Error(rw, "acción descoñecida", http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Printf("ficheiros: %s: %s %s/%s: %v", user, accion, res.SyncthingID, rel, err)
		msg = message(err)
	} else {
		log.Printf("ficheiros: %s: %s %s/%s", user, accion, res.SyncthingID, rel)
	}
	w.sessions.SetFlash(r, err == nil, msg)
	http.Redirect(rw, r, back, http.StatusSeeOther)
}

// upload garda os ficheiros dun formulario multipart en rel, en streaming
// (sen gardar o corpo en memoria nin en temporais de Go).
func (w *Web) upload(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	extend(rw)
	r.Body = http.MaxBytesReader(rw, r.Body, w.opts.MaxUpload)
	back := link(res.ID, rel, true)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(rw, "petición non válida", http.StatusBadRequest)
		return
	}
	var ok, failed []string
	tooBig := func(err error) bool {
		var mbe *http.MaxBytesError
		return errors.As(err, &mbe)
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			log.Printf("ficheiros: %s: subida a %s/%s: %v", user, res.SyncthingID, rel, err)
			if tooBig(err) {
				failed = append(failed, fmt.Sprintf("a subida pasa do máximo (%s)", humanSize(w.opts.MaxUpload)))
			} else {
				failed = append(failed, "a subida cortouse")
			}
			break
		}
		name := part.FileName()
		if part.FormName() != "ficheiro" || name == "" {
			part.Close()
			continue
		}
		// Algúns navegadores envían a ruta enteira.
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		final, err := w.files.Upload(fres(res), rel, name, part)
		part.Close()
		if err != nil {
			log.Printf("ficheiros: %s: subir %s a %s/%s: %v", user, name, res.SyncthingID, rel, err)
			if tooBig(err) {
				failed = append(failed, fmt.Sprintf("«%s»: a subida pasa do máximo (%s)", name, humanSize(w.opts.MaxUpload)))
				break // o resto do corpo xa non se pode ler
			}
			failed = append(failed, "«"+name+"»: "+lowerFirst(message(err)))
			continue
		}
		log.Printf("ficheiros: %s: subido %s/%s", user, res.SyncthingID, path.Join(rel, final))
		ok = append(ok, final)
	}
	var msg string
	switch {
	case len(ok) == 0 && len(failed) == 0:
		msg = "Escolle polo menos un ficheiro."
	case len(failed) == 0 && len(ok) == 1:
		msg = "Subido «" + ok[0] + "»."
	case len(failed) == 0:
		msg = fmt.Sprintf("Subidos %d ficheiros.", len(ok))
	default:
		msg = fmt.Sprintf("Subidos %d ficheiros; con problemas: %s", len(ok), strings.Join(failed, "; "))
	}
	w.sessions.SetFlash(r, len(failed) == 0 && len(ok) > 0, msg)
	http.Redirect(rw, r, back, http.StatusSeeOther)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToLower(string(r[0])) + string(r[1:])
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	s := strconv.FormatFloat(v, 'f', 1, 64)
	s = strings.TrimSuffix(strings.ReplaceAll(s, ".", ","), ",0")
	return s + " " + string("KMGTPE"[exp]) + "B"
}
