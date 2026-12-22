package webfiles

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lindae-coop/syncply/internal/files/view"
)

var hashRe = regexp.MustCompile(`name="hash" value="([0-9a-f]{64})"`)

func TestViewAndRaw(t *testing.T) {
	e := newEnv(t, 1<<20)
	dir := filepath.Join(e.groups, "equipo")
	os.WriteFile(filepath.Join(dir, "foto.png"), []byte("\x89PNG..."), 0o644)
	os.WriteFile(filepath.Join(dir, "doc.pdf"), []byte("%PDF-1.4"), 0o644)
	os.WriteFile(filepath.Join(dir, "x.svg"), []byte(`<svg onload="alert(1)"/>`), 0o644)
	os.WriteFile(filepath.Join(dir, "p.html"), []byte(`<script>alert(1)</script>`), 0o644)
	os.WriteFile(filepath.Join(dir, "bin.txt"), []byte("a\x00b"), 0o644)
	os.WriteFile(filepath.Join(dir, "app.exe"), []byte("MZ"), 0o644)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")

	// A listaxe leva á páxina de cada ficheiro e ten a descarga á parte.
	list := a.get(root + "docs/").Body.String()
	if !strings.Contains(list, `href="`+root+`docs/informe.txt?ver=1"`) || !strings.Contains(list, `href="`+root+`docs/informe.txt" download`) {
		t.Fatalf("listaxe:\n%s", list)
	}

	rec := a.get(root + "docs/informe.txt?ver=1")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, `<pre class="texto">0123456789</pre>`) || !strings.Contains(b, "?editar=1") {
		t.Fatalf("texto: %d\n%s", rec.Code, b)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "media-src 'self'") {
		t.Fatal("CSP da páxina")
	}
	// Páxinas de ficheiros: máis anchas (clase no body) e con borrado.
	os.WriteFile(filepath.Join(dir, "docs", "borrame.txt"), []byte("x"), 0o644)
	if b := a.get(root + "docs/borrame.txt?ver=1").Body.String(); !strings.Contains(b, `<body class="ficheiros">`) ||
		!strings.Contains(b, `action="`+root+`docs/borrame.txt?accion=borrar"`) {
		t.Fatalf("clase ou borrado:\n%s", b)
	}
	rec = a.do(http.MethodPost, root+"docs/borrame.txt?accion=borrar", "application/x-www-form-urlencoded", nil, nil)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != root+"docs/" {
		t.Fatalf("borrar desde a páxina do ficheiro: %d %q", rec.Code, loc)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "borrame.txt")); !os.IsNotExist(err) {
		t.Fatalf("segue no recurso: %v", err)
	}
	// HTML: vese escapado no <pre>, nunca inline.
	if b := a.get(root + "p.html?ver=1").Body.String(); !strings.Contains(b, "&lt;script&gt;") || strings.Contains(b, "<script>alert") {
		t.Fatalf("html:\n%s", b)
	}
	for _, c := range []struct{ file, kind string }{
		{"foto.png", `<img src="` + root + `foto.png?bruto=1"`},
		{"doc.pdf", `<object data="` + root + `doc.pdf?bruto=1" type="application/pdf"`},
		{"bin.txt", "Non parece texto"},
		{"app.exe", "non se pode ver na web"},
	} {
		if b := a.get(root + c.file + "?ver=1").Body.String(); !strings.Contains(b, c.kind) {
			t.Errorf("%s: sen %q", c.file, c.kind)
		}
	}

	// Bruto: inline só os tipos permitidos e sempre en sandbox (agás PDF).
	rec = a.get(root + "foto.png?bruto=1")
	h := rec.Header()
	if h.Get("Content-Type") != "image/png" || !strings.HasPrefix(h.Get("Content-Disposition"), "inline") ||
		!strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("png: %v", h)
	}
	rec = a.get(root + "doc.pdf?bruto=1")
	if h := rec.Header(); h.Get("Content-Type") != "application/pdf" || h.Get("X-Frame-Options") != "SAMEORIGIN" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Fatalf("pdf: %v", h)
	}
	if h := a.get(root + "docs/informe.txt?bruto=1").Header(); h.Get("Content-Type") != "text/plain; charset=utf-8" ||
		!strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("txt: %v", h)
	}
	// SVG: co seu tipo para o <img>, pero sempre como descarga e en sandbox.
	if h := a.get(root + "x.svg?bruto=1").Header(); h.Get("Content-Type") != "image/svg+xml" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") ||
		h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("svg: %v", h)
	}
	// Na súa páxina: só nun <img> (sen ligazón para abrilo) e editable.
	if b := a.get(root + "x.svg?ver=1").Body.String(); !strings.Contains(b, `<img src="`+root+`x.svg?bruto=1"`) ||
		strings.Contains(b, `<a href="`+root+`x.svg?bruto=1"`) || !strings.Contains(b, "x.svg?editar=1") || strings.Contains(b, "onload") {
		t.Fatalf("páxina do svg:\n%s", b)
	}
	os.WriteFile(filepath.Join(dir, "grande.svg"), bytes.Repeat([]byte("<!-- -->"), view.MaxInert/8+1), 0o644)
	if b := a.get(root + "grande.svg?ver=1").Body.String(); strings.Contains(b, "grande.svg?bruto=1") || !strings.Contains(b, "demasiado grande") {
		t.Fatalf("svg grande:\n%s", b)
	}
	for _, f := range []string{"p.html", "app.exe"} {
		h := a.get(root + f + "?bruto=1").Header()
		if h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
			t.Errorf("%s inline: %v", f, h)
		}
	}
	// Range no bruto (vídeos).
	rec = a.do(http.MethodGet, root+"docs/informe.txt?bruto=1", "", nil, map[string]string{"Range": "bytes=0-1"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "01" {
		t.Fatalf("Range: %d", rec.Code)
	}
}

func TestEditor(t *testing.T) {
	e := newEnv(t, 1<<20)
	p := filepath.Join(e.groups, "equipo", "docs", "notas.txt")
	os.WriteFile(p, []byte("liña 1\r\nliña 2\r\n"), 0o644)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	file := root + "docs/notas.txt"

	b := a.get(file + "?editar=1").Body.String()
	m := hashRe.FindStringSubmatch(b)
	if m == nil || !strings.Contains(b, "<textarea name=\"contido\"") || !strings.Contains(b, "liña 1\r\nliña 2") {
		t.Fatalf("editor:\n%s", b)
	}
	base := m[1]
	// O navegador envía CRLF; gárdase co estilo do orixinal (CRLF).
	if msg, ok := a.form(file+"?accion=gardar", url.Values{"hash": {base}, "contido": {"liña 1\r\nliña 2\r\nliña 3"}}); !ok || !strings.Contains(msg, "Gardado") {
		t.Fatal(msg)
	}
	if got, _ := os.ReadFile(p); string(got) != "liña 1\r\nliña 2\r\nliña 3\r\n" {
		t.Fatalf("gardado: %q", got)
	}
	// Coa versión vella: conflito, non se toca e o texto volve ao editor.
	rec := a.do(http.MethodPost, file+"?accion=gardar", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"hash": {base}, "contido": {"o meu texto"}}.Encode()), nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "o meu texto") || !strings.Contains(rec.Body.String(), `name="copia"`) {
		t.Fatalf("conflito: %d\n%s", rec.Code, rec.Body)
	}
	if got, _ := os.ReadFile(p); string(got) != "liña 1\r\nliña 2\r\nliña 3\r\n" {
		t.Fatalf("sobrescribiu: %q", got)
	}
	// Gardar como copia.
	if msg, ok := a.form(file+"?accion=gardar", url.Values{"hash": {base}, "contido": {"o meu texto"}, "copia": {"1"}}); !ok || !strings.Contains(msg, "copia web") {
		t.Fatal(msg)
	}
	copies, _ := filepath.Glob(filepath.Join(e.groups, "equipo", "docs", "notas (copia web *).txt"))
	if len(copies) != 1 {
		t.Fatalf("copia: %v", copies)
	}
	if got, _ := os.ReadFile(copies[0]); string(got) != "o meu texto\r\n" { // estilo do orixinal
		t.Fatalf("copia: %q", got)
	}

	// Ficheiro novo (sen extensión → .txt) e editalo.
	if rec := a.do(http.MethodPost, root+"docs/?accion=texto", "application/x-www-form-urlencoded", strings.NewReader("nome=lista"), nil); rec.Code != http.StatusSeeOther ||
		!strings.HasSuffix(rec.Header().Get("Location"), "docs/lista.txt?editar=1&novo=1") {
		t.Fatalf("novo: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if fi, err := os.Stat(filepath.Join(e.groups, "equipo", "docs", "lista.txt")); err != nil || fi.Size() != 0 {
		t.Fatal(err)
	}
	if msg, ok := a.form(root+"docs/?accion=texto", url.Values{"nome": {"lista.txt"}}); ok || !strings.Contains(msg, "Xa existe") {
		t.Fatalf("novo repetido: %q", msg)
	}
	if msg, ok := a.form(root+"docs/?accion=texto", url.Values{"nome": {"x.exe"}}); ok || !strings.Contains(msg, "texto") {
		t.Fatalf("novo non texto: %q", msg)
	}
	// Non editables: binario, tipo non textual.
	os.WriteFile(filepath.Join(e.groups, "equipo", "bin.txt"), []byte("a\x00b"), 0o644)
	if rec := a.get(root + "bin.txt?editar=1"); rec.Code != http.StatusSeeOther {
		t.Fatalf("editar binario: %d", rec.Code)
	}
	if msg, ok := a.form(root+"bin.txt?accion=gardar", url.Values{"hash": {"x"}, "contido": {"x"}}); ok || !strings.Contains(msg, "texto") {
		t.Fatalf("gardar binario: %q", msg)
	}
}

func TestEditorReadOnly(t *testing.T) {
	e := newEnv(t, 1<<20)
	if _, err := e.db.Exec(`INSERT INTO grants (resource_id, subject_type, subject_id, perm)
		SELECT r.id, 'user', u.id, 'read' FROM resources r, users u WHERE r.name = 'outro' AND u.name = 'alice'`); err != nil {
		t.Fatal(err)
	}
	a := e.login(t, "alice", "contrasinal-a")
	ro := resID(t, e, "alice", "outro")
	if b := a.get(ro + "de-bob.txt?ver=1").Body.String(); !strings.Contains(b, "privado") || strings.Contains(b, "?editar=1") ||
		strings.Contains(b, "?accion=borrar") {
		t.Fatalf("só lectura:\n%s", b)
	}
	if msg, ok := a.form(ro+"de-bob.txt?accion=gardar", url.Values{"hash": {"x"}, "contido": {"pisado"}}); ok || !strings.Contains(msg, "lectura") {
		t.Fatalf("gardar en só lectura: %q", msg)
	}
	if msg, ok := a.form(ro+"?accion=texto", url.Values{"nome": {"n.txt"}}); ok || !strings.Contains(msg, "lectura") {
		t.Fatalf("novo en só lectura: %q", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(e.groups, "outro", "de-bob.txt")); string(got) != "privado" {
		t.Fatal("cambiou")
	}
}

func TestGridAndThumbs(t *testing.T) {
	e := newEnv(t, 1<<20)
	dir := filepath.Join(e.groups, "equipo")
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	var buf bytes.Buffer
	png.Encode(&buf, img)
	os.WriteFile(filepath.Join(dir, "foto.png"), buf.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "rota.jpg"), []byte("non é jpeg"), 0o644)
	os.WriteFile(filepath.Join(dir, "debuxo.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")

	if b := a.get(root).Body.String(); strings.Contains(b, "miniatura=1") || !strings.Contains(b, `href="?vista=grade"`) {
		t.Fatalf("lista por defecto:\n%s", b)
	}
	rec := a.get(root + "?vista=grade")
	b := rec.Body.String()
	if !strings.Contains(b, `<img src="`+root+`foto.png?miniatura=1"`) || !strings.Contains(b, `<img src="`+root+`debuxo.svg?bruto=1" alt="" loading="lazy" width="128" height="128" class="vector">`) || !strings.Contains(b, `href="?vista=lista"`) || strings.Contains(b, "docs?miniatura") {
		t.Fatalf("grade:\n%s", b)
	}
	// A vista lémbrase noutras carpetas (cookie).
	a.cookies = append(a.cookies, rec.Result().Cookies()...)
	if b := a.get(root + "docs/").Body.String(); !strings.Contains(b, `class="grade"`) {
		t.Fatal("non lembra a grade")
	}

	rec = a.get(root + "foto.png?miniatura=1")
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("miniatura: %d %v", rec.Code, h)
	}
	cfg, err := jpeg.DecodeConfig(rec.Body)
	if err != nil || cfg.Width != 256 || cfg.Height != 170 {
		t.Fatalf("miniatura: %v %+v", err, cfg)
	}
	// Revalidación (Last-Modified do orixinal).
	rec = a.do(http.MethodGet, root+"foto.png?miniatura=1", "", nil, map[string]string{"If-Modified-Since": h.Get("Last-Modified")})
	if rec.Code != http.StatusNotModified {
		t.Fatalf("304: %d", rec.Code)
	}
	if rec := a.get(root + "rota.jpg?miniatura=1"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/gif" {
		t.Fatalf("danada: %d %v", rec.Code, rec.Header())
	} else if g, err := gif.Decode(rec.Body); err != nil || g.Bounds().Dx() != 1 {
		t.Fatalf("GIF baleiro: %v", err)
	}
	for _, f := range []string{"docs/informe.txt", "non-existe.png"} {
		if rec := a.get(root + f + "?miniatura=1"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", f, rec.Code)
		}
	}
	// Doutro usuario: non.
	if rec := a.get(resID(t, e, "bob", "outro") + "x.png?miniatura=1"); rec.Code == 200 {
		t.Fatal("miniatura allea")
	}
}

func TestMarkdownPage(t *testing.T) {
	e := newEnv(t, 1<<20)
	dir := filepath.Join(e.groups, "equipo")
	os.WriteFile(filepath.Join(dir, "foto.png"), []byte("\x89PNG..."), 0o644)
	os.WriteFile(filepath.Join(dir, "docs", "LEME.md"), []byte("\ufeff# Ola\n\n![f](../foto.png) [informe](informe.txt) [arriba](../) [raíz](/docs) [fóra](../../../../etc/passwd)\n\n<b>cru</b>\n"), 0o644)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	page := root + "docs/LEME.md"

	b := a.get(page + "?ver=1").Body.String()
	for _, want := range []string{
		`<div class="markdown"><h1 id="md-ola">Ola</h1>`,
		`<img src="` + root + `foto.png?bruto=1" alt="f">`,
		`href="` + root + `docs/informe.txt?ver=1"`,
		`href="` + root + `"`, `href="` + root + `docs/"`,
		`href="` + root + `etc/passwd?ver=1"`, // non sae do recurso
		`href="` + page + `?ver=1&amp;fonte=1">Ver o código`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("sen %q", want)
		}
	}
	if strings.Contains(b, "<b>cru</b>") || strings.Contains(b, "\ufeff") {
		t.Errorf("HTML en bruto ou BOM:\n%s", b)
	}
	// O código, coa ligazón de volta.
	b = a.get(page + "?ver=1&fonte=1").Body.String()
	if !strings.Contains(b, `<pre class="texto"># Ola`) || !strings.Contains(b, `href="`+page+`?ver=1">Ver formatado`) || strings.Contains(b, `class="markdown"`) {
		t.Fatalf("código:\n%s", b)
	}
	// Editor: resaltado só para Markdown.
	if b := a.get(page + "?editar=1").Body.String(); !strings.Contains(b, `data-resaltar="markdown"`) || !strings.Contains(b, `<script src="/static/editor.js" defer>`) {
		t.Fatalf("editor md:\n%s", b)
	}
	if b := a.get(root + "docs/informe.txt?editar=1").Body.String(); strings.Contains(b, "data-resaltar") || strings.Contains(b, "editor.js") {
		t.Fatal("resaltado nun .txt")
	}
	rec := a.get("/static/editor.js")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(rec.Body.String(), "data-resaltar") {
		t.Fatalf("editor.js: %d %v", rec.Code, rec.Header())
	}

	// Ligazón pública: renderizado, sen as ligazóns relativas.
	p := a.share(page, url.Values{"dias": {"7"}})
	anon := &client{t: t, h: e.h}
	b = anon.get(p).Body.String()
	if !strings.Contains(b, `<h1 id="md-ola">`) || strings.Contains(b, "foto.png") || strings.Contains(b, "informe.txt") ||
		!strings.Contains(b, `href="`+p+`?fonte=1"`) {
		t.Fatalf("pública:\n%s", b)
	}
	if b := anon.get(p + "?fonte=1").Body.String(); !strings.Contains(b, `<pre class="texto">`) {
		t.Fatalf("pública, código:\n%s", b)
	}
}
