package webfiles

import (
	"bytes"
	"errors"
	"html/template"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/files"
	"github.com/lindae-coop/syncply/internal/files/view"
	"github.com/lindae-coop/syncply/internal/thumbs"
	"github.com/lindae-coop/syncply/internal/webcore"
)

// filePageCSP: a da web máis audio, vídeo e o PDF (<object>) (todo desta
// orixe, servido por raw coas súas propias restricións).
const filePageCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; media-src 'self'; frame-src 'self'; object-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// rawCSP: o contido dos usuarios ábrese nun documento sen orixe (sandbox):
// mesmo se o navegador o interpretase como HTML, non executaría scripts nin
// usaría a sesión.
const rawCSP = "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'"

// rawPDFCSP: o visor de PDF dos navegadores non funciona en sandbox. O PDF
// non é HTML da nosa orixe (o visor é do navegador) e pódese mostrar só no
// marco da páxina do ficheiro.
const rawPDFCSP = "default-src 'none'; object-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"

type fileData struct {
	Name     string
	Size     int64
	ModTime  time.Time
	Conflict bool
	Act      string // URL do ficheiro: descarga e accións (?accion=…)
	Kind     string // imaxe, audio, video, pdf, texto ou ""
	Text     string // contido (texto)
	Note     string // por que non se mostra
	Editable bool
	Inert    bool // só dentro dun <img>, sen ligazón para abrilo (SVG)
	// Markdown: HTML renderizado (Kind "markdown") e as ligazóns para
	// cambiar entre el e o código.
	HTML        template.HTML
	SourceURL   string
	RenderedURL string
}

type editData struct {
	Lang     string // resaltado no editor (editor.js): "markdown" ou ""
	Content  string
	Hash     string
	Conflict bool // cambiou mentres se editaba
	New      bool // ficheiro recén creado
}

var kindNames = map[view.Kind]string{
	view.Image: "imaxe", view.Audio: "audio", view.Video: "video", view.PDF: "pdf", view.Text: "texto",
}

// fileView é a páxina dun ficheiro: datos, descarga, edición e
// previsualización se o tipo a ten.
func (w *Web) fileView(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	fr := fres(res)
	fi, err := w.files.Stat(fr, rel)
	if err != nil || fi.IsDir() {
		w.notFound(rw, user)
		return
	}
	t := view.Lookup(rel)
	fd := &fileData{Name: path.Base(rel), Size: fi.Size(), ModTime: fi.ModTime(), Conflict: files.Conflict(path.Base(rel)),
		Act: link(res.ID, rel, false), Kind: kindNames[t.Kind]}
	if t.Kind == view.Text {
		b, _, err := w.files.ReadAll(fr, rel, view.MaxText)
		switch {
		case errors.Is(err, files.ErrTooBig):
			fd.Kind, fd.Note = "", "É demasiado grande para velo aquí (máis de "+humanSize(view.MaxText)+"): descárgao para abrilo."
		case err != nil:
			w.notFound(rw, user)
			return
		case !view.TextOK(b):
			fd.Kind, fd.Note = "", "Non parece texto: descárgao para abrilo."
		default:
			fd.Text = view.ForEditor(b)
			fd.Editable = res.Write && t.Editable
			w.markdown(fd, t, b, fd.Act+"?ver=1", fd.Act+"?ver=1&fonte=1", r.URL.Query().Has("fonte"), w.resolver(res, rel))
		}
	} else {
		// SVG: vese como imaxe e edítase como texto (o editor comproba o
		// contido).
		fd.Editable = res.Write && t.Editable
	}
	inert(fd, t)
	p := w.newPage(r, user, res, rel, false)
	p.File = fd
	p.Share = w.shareForm(r, res)
	rw.Header().Set("Content-Security-Policy", filePageCSP)
	tmpl.Render(rw, http.StatusOK, "ficheiro", p)
}

// raw serve o contido para mostralo no navegador, só para os tipos da lista
// de view (os demais, coma unha descarga).
func (w *Web) raw(rw http.ResponseWriter, r *http.Request, fr files.Resource, rel string) {
	t := view.Lookup(rel)
	if t.MIME == "" {
		w.download(rw, r, fr, rel)
		return
	}
	f, fi, err := w.files.Open(fr, rel)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	defer f.Close()
	extend(rw)
	h := rw.Header()
	h.Set("Content-Type", t.MIME)
	disp := "inline"
	if t.Attachment {
		// Abrilo directamente descárgao; un <img> móstrao igual.
		disp = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": path.Base(rel)}))
	if t.Kind == view.PDF {
		h.Set("Content-Security-Policy", rawPDFCSP)
		h.Set("X-Frame-Options", "SAMEORIGIN")
	} else {
		h.Set("Content-Security-Policy", rawCSP)
	}
	// Permite reutilizalo (p. ex. ao avanzar nun vídeo) mentres non cambie.
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(rw, r, "", fi.ModTime(), f)
}

// editLang: linguaxe do resaltado no editor.
func editLang(rel string) string {
	if view.Lookup(rel).Markdown {
		return "markdown"
	}
	return ""
}

// markdown mostra renderizado un texto Markdown (salvo se se pide o código,
// source) e pon as ligazóns para cambiar entre as dúas vistas. Se falla,
// queda o código.
func (w *Web) markdown(fd *fileData, t view.Type, b []byte, rendered, sourceURL string, source bool, resolve view.Resolver) {
	if !t.Markdown {
		return
	}
	if source {
		fd.RenderedURL = rendered
		return
	}
	h, err := view.Markdown(view.TrimBOM(b), resolve)
	if err != nil {
		log.Printf("ficheiros: markdown de %s: %v", fd.Name, err)
		return
	}
	fd.Kind, fd.HTML, fd.SourceURL = "markdown", h, sourceURL
}

// resolver traduce as ligazóns relativas dun Markdown do recurso res (no
// ficheiro rel): imaxes ao seu contido (só tipos de imaxe), carpetas á
// súa listaxe e ficheiros á súa páxina. As rutas que empezan por / son
// desde a raíz do recurso; nunca se sae del.
func (w *Web) resolver(res *accounts.Resource, rel string) view.Resolver {
	dir := path.Dir("/" + rel)
	return func(dest string, image bool) string {
		target := dest
		if !strings.HasPrefix(target, "/") {
			target = path.Join(dir, target)
		}
		clean, err := files.CleanPath(strings.TrimPrefix(path.Clean("/"+target), "/"))
		if err != nil {
			return ""
		}
		if image {
			if view.Lookup(clean).Kind != view.Image {
				return ""
			}
			return link(res.ID, clean, false) + "?bruto=1"
		}
		if clean == "" {
			return link(res.ID, "", true)
		}
		if fi, err := w.files.Stat(fres(res), clean); err == nil && fi.IsDir() {
			return link(res.ID, clean, true)
		}
		return link(res.ID, clean, false) + "?ver=1"
	}
}

// inert prepara a vista dos tipos que só se mostran nun <img> (SVG): sen
// ligazón para abrilos e só ata view.MaxInert.
func inert(fd *fileData, t view.Type) {
	if !t.Attachment {
		return
	}
	fd.Inert = true
	if fd.Size > view.MaxInert {
		fd.Kind, fd.Note = "", "É demasiado grande para velo aquí (máis de "+humanSize(view.MaxInert)+"): descárgao para abrilo."
	}
}

// editable le o ficheiro para editalo; se non se pode, devolve a mensaxe
// para o usuario.
func (w *Web) editable(res *accounts.Resource, rel string) ([]byte, string) {
	if !res.Write {
		return nil, "Só tes permiso de lectura neste recurso."
	}
	if !view.Lookup(rel).Editable {
		return nil, "Este tipo de ficheiro non se pode editar na web."
	}
	b, _, err := w.files.ReadAll(fres(res), rel, view.MaxText)
	switch {
	case errors.Is(err, files.ErrTooBig):
		return nil, "É demasiado grande para editalo na web (máis de " + humanSize(view.MaxText) + ")."
	case err != nil:
		return nil, message(err)
	case !view.TextOK(b):
		return nil, "Non parece texto: non se pode editar na web."
	}
	return b, ""
}

func (w *Web) editor(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	b, msg := w.editable(res, rel)
	if msg != "" {
		w.sessions.SetFlash(r, false, msg)
		http.Redirect(rw, r, link(res.ID, rel, false)+"?ver=1", http.StatusSeeOther)
		return
	}
	p := w.newPage(r, user, res, rel, false)
	p.File = &fileData{Name: path.Base(rel), Act: link(res.ID, rel, false)}
	p.Edit = &editData{Content: view.ForEditor(b), Hash: files.Hash(b), New: r.URL.Query().Has("novo"), Lang: editLang(rel)}
	tmpl.Render(rw, http.StatusOK, "editor", p)
}

// save garda o texto do editor. Se o ficheiro cambiou desde que se abriu
// (outro equipo por Syncthing, outra lapela), non o sobrescribe: volve ao
// editor co texto e ofrece gardalo como copia.
func (w *Web) save(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	fr := fres(res)
	view1 := link(res.ID, rel, false) + "?ver=1"
	text, base := r.PostForm.Get("contido"), r.PostForm.Get("hash")
	fail := func(msg string) {
		w.sessions.SetFlash(r, false, msg)
		http.Redirect(rw, r, view1, http.StatusSeeOther)
	}
	if r.PostForm.Get("copia") == "1" {
		if !res.Write || !view.Lookup(rel).Editable {
			fail("Non se pode gardar.")
			return
		}
		// O estilo (saltos, BOM) é o do orixinal, se aínda se pode ler.
		orig, _ := w.editable(res, rel)
		content := view.Restyle(orig, text)
		if len(content) > view.MaxText {
			fail("O texto é demasiado grande (máis de " + humanSize(view.MaxText) + ").")
			return
		}
		dir := path.Dir("/" + rel)[1:]
		final, err := w.files.Upload(fr, dir, copyName(path.Base(rel), time.Now()), bytes.NewReader(content))
		if err != nil {
			log.Printf("ficheiros: %s: copia de %s/%s: %v", user, res.SyncthingID, rel, err)
			fail(message(err))
			return
		}
		log.Printf("ficheiros: %s: gardada copia %s/%s", user, res.SyncthingID, path.Join(dir, final))
		w.sessions.SetFlash(r, true, "Gardado como «"+final+"».")
		http.Redirect(rw, r, link(res.ID, path.Join(dir, final), false)+"?ver=1", http.StatusSeeOther)
		return
	}
	orig, msg := w.editable(res, rel)
	if msg != "" {
		fail(msg)
		return
	}
	content := view.Restyle(orig, text)
	if len(content) > view.MaxText {
		fail("O texto é demasiado grande (máis de " + humanSize(view.MaxText) + ").")
		return
	}
	if files.Hash(orig) == base && bytes.Equal(content, orig) {
		w.sessions.SetFlash(r, true, "Sen cambios.")
		http.Redirect(rw, r, view1, http.StatusSeeOther)
		return
	}
	err := w.files.Replace(fr, rel, base, content)
	if errors.Is(err, files.ErrChanged) {
		log.Printf("ficheiros: %s: conflito ao gardar %s/%s", user, res.SyncthingID, rel)
		p := w.newPage(r, user, res, rel, false)
		p.File = &fileData{Name: path.Base(rel), Act: link(res.ID, rel, false)}
		p.Edit = &editData{Content: strings.ReplaceAll(text, "\r\n", "\n"), Hash: base, Conflict: true, Lang: editLang(rel)}
		tmpl.Render(rw, http.StatusConflict, "editor", p)
		return
	}
	if err != nil {
		log.Printf("ficheiros: %s: gardar %s/%s: %v", user, res.SyncthingID, rel, err)
		fail(message(err))
		return
	}
	log.Printf("ficheiros: %s: gardado %s/%s", user, res.SyncthingID, rel)
	w.sessions.SetFlash(r, true, "Gardado. A versión anterior está na papeleira do recurso.")
	http.Redirect(rw, r, view1, http.StatusSeeOther)
}

// copyName: «nome (copia web AAAA-MM-DD HHMM).ext».
func copyName(name string, t time.Time) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base, ext = name, ""
	}
	return base + " (copia web " + t.Local().Format("2006-01-02 1504") + ")" + ext
}

// newText crea un ficheiro de texto baleiro na carpeta rel e abre o editor.
func (w *Web) newText(rw http.ResponseWriter, r *http.Request, user string, res *accounts.Resource, rel string) {
	back := link(res.ID, rel, true)
	name := strings.TrimSpace(r.PostForm.Get("nome"))
	if name != "" && path.Ext(name) == "" {
		name += ".txt"
	}
	var err error
	switch {
	case name != "" && !view.Lookup(name).Editable:
		err = errNotText
	default:
		err = w.files.Create(fres(res), rel, name, nil)
	}
	if err != nil {
		log.Printf("ficheiros: %s: novo texto %s/%s: %v", user, res.SyncthingID, path.Join(rel, name), err)
		msg := message(err)
		if errors.Is(err, errNotText) {
			msg = "Só se poden crear ficheiros de texto (.txt, .md, .csv…)."
		}
		w.sessions.SetFlash(r, false, msg)
		http.Redirect(rw, r, back, http.StatusSeeOther)
		return
	}
	log.Printf("ficheiros: %s: novo texto %s/%s", user, res.SyncthingID, path.Join(rel, name))
	w.sessions.SetFlash(r, true, "Creado «"+name+"».")
	http.Redirect(rw, r, link(res.ID, path.Join(rel, name), false)+"?editar=1&novo=1", http.StatusSeeOther)
}

var errNotText = errors.New("non é texto")

// Vista das carpetas: ?vista=grade ou ?vista=lista cámbiana e queda nunha
// cookie para as demais carpetas.
const viewCookie = "syncply_vista"

func gridView(rw http.ResponseWriter, r *http.Request) bool {
	if v := r.URL.Query().Get("vista"); v == "grade" || v == "lista" {
		http.SetCookie(rw, &http.Cookie{Name: viewCookie, Value: v, Path: Prefix, MaxAge: 365 * 24 * 3600,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: webcore.SecureCookies()})
		return v == "grade"
	}
	c, err := r.Cookie(viewCookie)
	return err == nil && c.Value == "grade"
}

// thumb serve a miniatura dunha imaxe (xérase a primeira vez).
func (w *Web) thumb(rw http.ResponseWriter, r *http.Request, fr files.Resource, rel string) {
	if w.opts.Thumbs == nil || !thumbs.Supported(rel) {
		http.NotFound(rw, r)
		return
	}
	fi, err := w.files.Stat(fr, rel)
	if err != nil || fi.IsDir() {
		http.NotFound(rw, r)
		return
	}
	key := thumbs.Key(fr.SyncthingID, fr.Path, rel, strconv.FormatInt(fi.Size(), 10), strconv.FormatInt(fi.ModTime().UnixNano(), 10))
	p, err := w.opts.Thumbs.Get(r.Context(), key, rel, func() (io.ReadSeekCloser, error) {
		f, _, err := w.files.Open(fr, rel)
		return f, err
	})
	h := rw.Header()
	h.Set("Content-Security-Policy", rawCSP)
	h.Set("Cache-Control", "private, no-cache")
	if errors.Is(err, thumbs.ErrNone) {
		// Imaxe danada ou demasiado grande: un GIF transparente deixa ver a
		// icona que hai debaixo (cun 404, o navegador mostraría unha imaxe
		// rota).
		h.Set("Content-Type", "image/gif")
		http.ServeContent(rw, r, "", fi.ModTime(), bytes.NewReader(emptyGIF))
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("ficheiros: miniatura de %s/%s: %v", fr.SyncthingID, rel, err)
		}
		http.NotFound(rw, r)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	defer f.Close()
	h.Set("Content-Type", "image/jpeg")
	http.ServeContent(rw, r, "", fi.ModTime(), f)
}

// emptyGIF: GIF transparente de 1×1.
var emptyGIF = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\x00\x00\x00!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
