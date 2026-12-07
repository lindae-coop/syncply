package webfiles

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var shareURLRe = regexp.MustCompile(`http://srv(/p/[A-Za-z0-9_-]{22})`)

// share crea unha ligazón para target e devolve a súa ruta (/p/<token>).
func (c *client) share(target string, v url.Values) string {
	c.t.Helper()
	rec := c.do(http.MethodPost, target+"?accion=compartir", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()), nil)
	m := shareURLRe.FindStringSubmatch(rec.Body.String())
	if rec.Code != 200 || m == nil {
		c.t.Fatalf("compartir %s: %d %s", target, rec.Code, rec.Header().Get("Location"))
	}
	return m[1]
}

func TestPublicFile(t *testing.T) {
	e := newEnv(t, 1<<20)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	if b := a.get(root + "docs/informe.txt?ver=1").Body.String(); !strings.Contains(b, "accion=compartir") {
		t.Fatal("sen formulario de compartir")
	}
	p := a.share(root+"docs/informe.txt", url.Values{"dias": {"7"}})
	anon := &client{t: t, h: e.h}

	rec := anon.get(p)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, "informe.txt") || !strings.Contains(b, p+"?descargar=1") ||
		!strings.Contains(b, "0123456789") || rec.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("páxina: %d\n%s", rec.Code, b)
	}
	if strings.Contains(b, "Saír") || strings.Contains(b, "alice") {
		t.Fatal("a páxina pública mostra a sesión ou o usuario")
	}
	rec = anon.get(p + "?descargar=1")
	if rec.Body.String() != "0123456789" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("descarga: %v", rec.Header())
	}
	if h := anon.get(p + "?bruto=1").Header(); !strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("bruto: %v", h)
	}
	// Nada máis aló do ficheiro.
	for _, x := range []string{p + "/x", p + "/..", p + "%2f..%2finforme.txt"} {
		if rec := anon.get(x); rec.Code == 200 {
			t.Errorf("%s: %d", x, rec.Code)
		}
	}
	// Na lista de alice, e revogar.
	list := a.get("/ficheiros/ligazons").Body.String()
	if !strings.Contains(list, "informe.txt") || !strings.Contains(list, "descargas: 1") || !strings.Contains(list, ">activa<") {
		t.Fatalf("lista:\n%s", list)
	}
	id := regexp.MustCompile(`name="id" value="(\d+)"`).FindStringSubmatch(list)[1]
	b2 := e.login(t, "bob", "contrasinal-b")
	if msg, ok := b2.form("/ficheiros/ligazons", url.Values{"id": {id}}); ok {
		t.Fatalf("bob revogou a de alice: %s", msg)
	}
	if anon.get(p).Code != 200 {
		t.Fatal("bob revogouna")
	}
	if msg, ok := a.form("/ficheiros/ligazons", url.Values{"id": {id}}); !ok {
		t.Fatal(msg)
	}
	if rec := anon.get(p); rec.Code != http.StatusNotFound {
		t.Fatalf("revogada: %d", rec.Code)
	}
	// SVG nunha ligazón pública: só nun <img> e o bruto como descarga.
	os.WriteFile(filepath.Join(e.groups, "equipo", "x.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	ps := a.share(root+"x.svg", url.Values{"dias": {"7"}})
	if b := anon.get(ps).Body.String(); !strings.Contains(b, `<img src="`+ps+`?bruto=1"`) || strings.Contains(b, `<a href="`+ps+`?bruto=1"`) {
		t.Fatalf("svg público:\n%s", b)
	}
	if h := anon.get(ps + "?bruto=1").Header(); h.Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") ||
		!strings.HasPrefix(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("svg público bruto: %v", h)
	}
}

func TestPublicDir(t *testing.T) {
	e := newEnv(t, 1<<20)
	os.WriteFile(filepath.Join(e.groups, "equipo", "docs", ".stfolder"), nil, 0o644)
	os.MkdirAll(filepath.Join(e.groups, "equipo", "docs", "sub dir"), 0o755)
	os.WriteFile(filepath.Join(e.groups, "equipo", "docs", "sub dir", "b.txt"), []byte("bbb"), 0o644)
	os.WriteFile(filepath.Join(e.groups, "equipo", "fora.txt"), []byte("non"), 0o644)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	p := a.share(root+"docs/", url.Values{"dias": {"3"}})
	anon := &client{t: t, h: e.h}

	b := anon.get(p).Body.String()
	if !strings.Contains(b, "informe.txt") || !strings.Contains(b, p+"/sub%20dir/") || strings.Contains(b, ".stfolder") {
		t.Fatalf("carpeta:\n%s", b)
	}
	if rec := anon.get(p + "/sub%20dir/b.txt?descargar=1"); rec.Body.String() != "bbb" {
		t.Fatalf("descarga en subcarpeta: %d", rec.Code)
	}
	if rec := anon.get(p + "/sub%20dir"); rec.Code != http.StatusMovedPermanently {
		t.Fatalf("subcarpeta sen /: %d", rec.Code)
	}
	for _, x := range []string{p + "/../fora.txt", p + "/%2e%2e/fora.txt", p + "/..%2ffora.txt", p + "/.stfolder?descargar=1"} {
		// Os ".." limpaos o mux (redirección a /p/fora.txt, outro token).
		rec := anon.get(x)
		if b := rec.Body.String(); b == "non" || rec.Code == 200 && strings.Contains(b, "fora.txt") {
			t.Errorf("%s: %d", x, rec.Code)
		}
	}
	rec := anon.get(p + "?zip=1")
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); !strings.Contains(got, "docs/sub dir/b.txt") || strings.Contains(got, "fora") || strings.Contains(got, ".st") {
		t.Fatalf("zip: %s", got)
	}
	// Límite do zip (o administrador pono a 0 MB).
	ad := e.adminLogin(t)
	if msg, ok := ad.form(AdminSharesPath, url.Values{"dias": {"30"}, "zip": {"0"}}); !ok {
		t.Fatal(msg)
	}
	if rec := anon.get(p + "?zip=1"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("zip grande: %d", rec.Code)
	}
	// Quen a creou perde o recurso: a ligazón deixa de funcionar.
	e.acc.SetGroups(t.Context(), "alice", nil)
	if rec := anon.get(p); rec.Code != http.StatusNotFound {
		t.Fatalf("sen acceso: %d", rec.Code)
	}
}

func TestPublicPasswordAndLimits(t *testing.T) {
	e := newEnv(t, 1<<20)
	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	p := a.share(root+"docs/informe.txt", url.Values{"dias": {"1"}, "contrasinal": {"abre-te"}, "descargas": {"1"}})
	anon := &client{t: t, h: e.h}
	b := anon.get(p).Body.String()
	if !strings.Contains(b, `type="password"`) || strings.Contains(b, "descargar=1") {
		t.Fatalf("sen pedir contrasinal:\n%s", b)
	}
	if rec := anon.get(p + "?descargar=1"); strings.Contains(rec.Body.String(), "0123456789") {
		t.Fatal("descarga sen contrasinal")
	}
	postTo := func(c *client, p, pass string) *http.Response {
		return c.do(http.MethodPost, p, "application/x-www-form-urlencoded", strings.NewReader(url.Values{"password": {pass}}.Encode()), nil).Result()
	}
	post := func(c *client, pass string) *http.Response {
		return postTo(c, p, pass)
	}
	if res := post(anon, "mal"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("contrasinal mal: %d", res.StatusCode)
	}
	res := post(anon, "abre-te")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("contrasinal: %d", res.StatusCode)
	}
	anon.cookies = res.Cookies()
	b = anon.get(p).Body.String()
	// Con máximo de descargas: sen previsualización.
	if !strings.Contains(b, "descargar=1") || strings.Contains(b, "0123456789") || !strings.Contains(b, "descargas restantes: 1") {
		t.Fatalf("aberta:\n%s", b)
	}
	if anon.get(p+"?bruto=1").Body.String() == "0123456789" {
		t.Fatal("bruto con límite de descargas")
	}
	if anon.get(p+"?descargar=1").Body.String() != "0123456789" {
		t.Fatal("descarga")
	}
	if rec := anon.get(p + "?descargar=1"); rec.Code != http.StatusNotFound {
		t.Fatalf("segunda descarga: %d", rec.Code)
	}
	// O contrasinal doutra ligazón non abre esta.
	p2 := a.share(root+"docs/informe.txt", url.Values{"dias": {"1"}, "contrasinal": {"outro-pw"}})
	if strings.Contains(anon.get(p2).Body.String(), "descargar=1") {
		t.Fatal("a sesión doutra ligazón abre esta")
	}
	// Demasiados intentos: bloqueo por ligazón (e por IP).
	for range 10 {
		postTo(&client{t: t, h: e.h}, p2, "x")
	}
	if res := postTo(&client{t: t, h: e.h}, p2, "outro-pw"); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("sen bloqueo: %d", res.StatusCode)
	}
}

func TestPublicUnknownAndForm(t *testing.T) {
	e := newEnv(t, 1<<20)
	anon := &client{t: t, h: e.h}
	for range 20 {
		if rec := anon.get("/p/AAAAAAAAAAAAAAAAAAAAAA"); rec.Code != http.StatusNotFound {
			t.Fatalf("descoñecido: %d", rec.Code)
		}
	}
	if rec := anon.get("/p/AAAAAAAAAAAAAAAAAAAAAA"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sen bloqueo por IP: %d", rec.Code)
	}
	// Outra IP (detrás do proxy) non está bloqueada.
	if rec := anon.do(http.MethodGet, "/p/AAAAAAAAAAAAAAAAAAAAAA", "", nil, map[string]string{"X-Forwarded-For": "1.2.3.4, 10.0.0.9"}); rec.Code != http.StatusNotFound {
		t.Fatalf("outra IP: %d", rec.Code)
	}

	a := e.login(t, "alice", "contrasinal-a")
	root := resID(t, e, "alice", "equipo")
	for _, v := range []url.Values{{"dias": {"31"}}, {"dias": {"0"}}, {"dias": {"7"}, "descargas": {"x"}}, {"dias": {"7"}, "contrasinal": {"ab"}}} {
		if msg, ok := a.form(root+"docs/informe.txt?accion=compartir", v); ok {
			t.Errorf("%v: %s", v, msg)
		}
	}
	// Só lectura: sen formulario e rexeitado.
	if _, err := e.db.Exec(`INSERT INTO grants (resource_id, subject_type, subject_id, perm)
		SELECT r.id, 'user', u.id, 'read' FROM resources r, users u WHERE r.name = 'outro' AND u.name = 'alice'`); err != nil {
		t.Fatal(err)
	}
	ro := resID(t, e, "alice", "outro")
	if strings.Contains(a.get(ro+"de-bob.txt?ver=1").Body.String(), "accion=compartir") {
		t.Fatal("formulario en só lectura")
	}
	if msg, ok := a.form(ro+"de-bob.txt?accion=compartir", url.Values{"dias": {"7"}}); ok || !strings.Contains(msg, "escritura") {
		t.Fatalf("compartir en só lectura: %q", msg)
	}
}

func (e *env) adminLogin(t *testing.T) *client {
	t.Helper()
	c := &client{t: t, h: e.h}
	rec := c.do(http.MethodPost, "/admin/login", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"user": {"admin"}, "password": {"contrasinal-admin"}}.Encode()), nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("admin: %d", rec.Code)
	}
	c.cookies = rec.Result().Cookies()
	return c
}

func TestAdminShares(t *testing.T) {
	e := newEnv(t, 1<<20)
	a := e.login(t, "alice", "contrasinal-a")
	p := a.share(resID(t, e, "alice", "equipo")+"docs/", url.Values{"dias": {"7"}})
	anon := &client{t: t, h: e.h}
	if rec := anon.get(AdminSharesPath); rec.Code != http.StatusSeeOther {
		t.Fatalf("sen sesión: %d", rec.Code)
	}
	if rec := a.get(AdminSharesPath); rec.Code != http.StatusSeeOther {
		t.Fatalf("usuario no panel: %d", rec.Code)
	}
	ad := e.adminLogin(t)
	if b := ad.get("/admin/").Body.String(); !strings.Contains(b, `href="/admin/ligazons"`) {
		t.Fatal("o panel non liga ás ligazóns")
	}
	b := ad.get(AdminSharesPath).Body.String()
	if !strings.Contains(b, "<strong>alice</strong>") || !strings.Contains(b, "docs") || !strings.Contains(b, `value="30"`) {
		t.Fatalf("panel:\n%s", b)
	}
	id := regexp.MustCompile(`name="id" value="(\d+)"`).FindStringSubmatch(b)[1]
	if msg, ok := ad.form(AdminSharesPath, url.Values{"id": {id}}); !ok {
		t.Fatal(msg)
	}
	if anon.get(p).Code != http.StatusNotFound {
		t.Fatal("non a revogou")
	}
	if msg, ok := ad.form(AdminSharesPath, url.Values{"dias": {"0"}, "zip": {"1"}}); ok {
		t.Fatalf("límite non válido: %s", msg)
	}
	if msg, ok := ad.form(AdminSharesPath, url.Values{"dias": {"60"}, "zip": {"100"}}); !ok {
		t.Fatal(msg)
	}
	a.share(resID(t, e, "alice", "equipo"), url.Values{"dias": {"45"}}) // agora permitido
}
