package webfiles

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/files"
	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/shares"
	"github.com/lindae-coop/syncply/internal/stapi"
	"github.com/lindae-coop/syncply/internal/store"
	"github.com/lindae-coop/syncply/internal/thumbs"
)

const srvID = "SERVERA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"

type fakeST struct{}

func (fakeST) MyID(context.Context) (string, error)                  { return srvID, nil }
func (fakeST) Devices(context.Context) ([]stapi.Obj, error)          { return nil, nil }
func (fakeST) EnsureDevice(context.Context, string, stapi.Obj) error { return nil }
func (fakeST) DeleteDevice(context.Context, string) error            { return nil }
func (fakeST) EnsureFolder(context.Context, string, stapi.Obj) error { return nil }
func (fakeST) DeleteFolder(context.Context, string) error            { return nil }
func (fakeST) Connections(context.Context) (map[string]stapi.Connection, error) {
	return nil, nil
}
func (fakeST) DeviceStats(context.Context) (map[string]stapi.DeviceStats, error) {
	return nil, nil
}

type env struct {
	h      http.Handler
	acc    *accounts.Service
	db     *store.DB
	groups string // directorio dos recursos
}

func newEnv(t *testing.T, maxUpload int64) *env {
	t.Helper()
	t.Setenv("SYNCPLY_DEV", "1")
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "syncply.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	groups := filepath.Join(dir, "grupos")
	acc, _ := accounts.New(db.DB, accounts.Options{GroupsDir: groups})
	for _, g := range []string{"equipo", "outro"} {
		if err := acc.CreateGroup(ctx, g, ""); err != nil {
			t.Fatal(err)
		}
	}
	acc.CreateUser(ctx, "alice", "contrasinal-a", []string{"equipo"})
	acc.CreateUser(ctx, "bob", "contrasinal-b", []string{"outro"})
	svc, err := pairing.NewService(ctx, pairing.Options{ServerAddresses: []string{"tcp://srv:22000"}, MaxDevicesPerUser: 2},
		acc, fakeST{}, pairing.SQLStore{DB: db.DB})
	if err != nil {
		t.Fatal(err)
	}
	web, err := pairing.NewWeb(svc, acc, pairing.WebOptions{PublicURL: "http://srv"})
	if err != nil {
		t.Fatal(err)
	}
	tc, err := thumbs.New(filepath.Join(dir, "miniaturas"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acc.EnsureAdmin(ctx, "admin", "contrasinal-admin"); err != nil {
		t.Fatal(err)
	}
	web.EnableAdmin(acc.AdminBackend())
	web.AdminPage("Ligazóns públicas", AdminSharesPath)
	wf := New(web.Sessions(), acc.UserResources, files.New(nil),
		Options{MaxUpload: maxUpload, Thumbs: tc, Shares: shares.New(db.DB, acc.UserResources), Admin: web})
	web.EnableFiles(wf.Register)
	os.MkdirAll(filepath.Join(groups, "equipo", "docs"), 0o755)
	os.WriteFile(filepath.Join(groups, "equipo", "docs", "informe.txt"), []byte("0123456789"), 0o644)
	os.WriteFile(filepath.Join(groups, "equipo", ".stfolder"), nil, 0o644)
	os.MkdirAll(filepath.Join(groups, "outro"), 0o755)
	os.WriteFile(filepath.Join(groups, "outro", "de-bob.txt"), []byte("privado"), 0o644)
	return &env{h: web.Handler(), acc: acc, db: db, groups: groups}
}

type client struct {
	t       *testing.T
	h       http.Handler
	cookies []*http.Cookie
}

func (e *env) login(t *testing.T, user, pass string) *client {
	t.Helper()
	c := &client{t: t, h: e.h}
	rec := c.do(http.MethodPost, "/login", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"user": {user}, "password": {pass}}.Encode()), nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login %s: %d", user, rec.Code)
	}
	c.cookies = rec.Result().Cookies()
	return c
}

func (c *client) do(method, target, ctype string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://srv"+target, body)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	for _, ck := range c.cookies {
		r.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, r)
	return rec
}

func (c *client) get(target string) *httptest.ResponseRecorder {
	return c.do(http.MethodGet, target, "", nil, nil)
}

// form envía un formulario e devolve a mensaxe que mostra a páxina de destino.
func (c *client) form(target string, v url.Values) (string, bool) {
	c.t.Helper()
	rec := c.do(http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()), nil)
	if rec.Code != http.StatusSeeOther {
		c.t.Fatalf("%s: %d %s", target, rec.Code, rec.Body)
	}
	return c.flash(rec.Header().Get("Location"))
}

var flashRe = regexp.MustCompile(`class="msg (okmsg|errmsg)">([^<]*)<`)

func (c *client) flash(loc string) (string, bool) {
	c.t.Helper()
	m := flashRe.FindStringSubmatch(c.get(loc).Body.String())
	if m == nil {
		c.t.Fatalf("%s sen mensaxe", loc)
	}
	return m[2], m[1] == "okmsg"
}

func (c *client) upload(target string, files map[string]string) (string, bool) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, body := range files {
		w, _ := mw.CreateFormFile("ficheiro", name)
		w.Write([]byte(body))
	}
	mw.Close()
	rec := c.do(http.MethodPost, target+"?accion=subir", mw.FormDataContentType(), &buf, nil)
	if rec.Code != http.StatusSeeOther {
		c.t.Fatalf("subida: %d %s", rec.Code, rec.Body)
	}
	return c.flash(rec.Header().Get("Location"))
}

func resID(t *testing.T, e *env, user, name string) string {
	t.Helper()
	list, err := e.acc.UserResources(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Name == name {
			return "/ficheiros/" + strconv.FormatInt(r.ID, 10) + "/"
		}
	}
	t.Fatalf("%s non ten %s", user, name)
	return ""
}

func TestFlow(t *testing.T) {
	e := newEnv(t, 1<<20)
	if rec := (&client{t: t, h: e.h}).get("/ficheiros/"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("sen sesión: %d", rec.Code)
	}
	a := e.login(t, "alice", "contrasinal-a")
	if rec := a.get("/"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/ficheiros/" {
		t.Fatalf("a raíz con sesión non leva aos ficheiros: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, p := range []string{"/vincular", "/equipos"} {
		if b := a.get(p).Body.String(); !strings.Contains(b, `<a href="/ficheiros/">Ficheiros</a>`) {
			t.Fatalf("%s non ten a pestana Ficheiros", p)
		}
	}
	if b := a.get("/equipos").Body.String(); !strings.Contains(b, `href="/ficheiros/">Ver os meus ficheiros`) {
		t.Fatal("/equipos non liga aos ficheiros propios")
	}
	idx := a.get("/ficheiros/").Body.String()
	if !strings.Contains(idx, ">equipo<") || strings.Contains(idx, "outro") {
		t.Fatalf("recursos de alice:\n%s", idx)
	}
	root := resID(t, e, "alice", "equipo")

	page := a.get(root).Body.String()
	if !strings.Contains(page, "docs") || strings.Contains(page, ".stfolder") {
		t.Fatalf("raíz:\n%s", page)
	}
	if rec := a.get(root + "docs"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != root+"docs/" {
		t.Fatalf("carpeta sen /: %d", rec.Code)
	}

	// Nomes que se escapan na URL (espazos, acentos, #, %): sen bucle de
	// redireccións, e a ligazón da listaxe leva á carpeta.
	for _, name := range []string{"Caso Dinahosting", "Ñandú e cía", "a#b", "100%"} {
		os.MkdirAll(filepath.Join(e.groups, "equipo", name), 0o755)
		os.WriteFile(filepath.Join(e.groups, "equipo", name, "dentro.txt"), []byte("ok"), 0o644)
		dir := root + url.PathEscape(name)
		if rec := a.get(dir); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != dir+"/" {
			t.Fatalf("%q sen /: %d %q", name, rec.Code, rec.Header().Get("Location"))
		}
		rec := a.get(dir + "/")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "dentro.txt") {
			t.Fatalf("%q: %d %q", name, rec.Code, rec.Header().Get("Location"))
		}
		if !strings.Contains(a.get(root).Body.String(), `href="`+dir+`/"`) {
			t.Fatalf("a listaxe non liga a %s/", dir)
		}
		if rec := a.get(dir + "/dentro.txt"); rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("descarga en %q: %d", name, rec.Code)
		}
	}

	// Descarga (e Range).
	rec := a.get(root + "docs/informe.txt")
	if rec.Code != 200 || rec.Body.String() != "0123456789" ||
		rec.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("descarga: %d %v", rec.Code, rec.Header())
	}
	rec = a.do(http.MethodGet, root+"docs/informe.txt", "", nil, map[string]string{"Range": "bytes=2-4"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" {
		t.Fatalf("Range: %d %q", rec.Code, rec.Body)
	}

	// Subir (dous, un repetido), carpeta, renomear, mover, papeleira.
	if msg, ok := a.upload(root+"docs/", map[string]string{"informe.txt": "novo", "ñandú.pdf": "pdf"}); !ok {
		t.Fatal(msg)
	}
	if b, _ := os.ReadFile(filepath.Join(e.groups, "equipo", "docs", "informe (2).txt")); string(b) != "novo" {
		t.Fatal("non gardou «informe (2).txt»")
	}
	if b, _ := os.ReadFile(filepath.Join(e.groups, "equipo", "docs", "informe.txt")); string(b) != "0123456789" {
		t.Fatal("sobrescribiu o orixinal")
	}
	if msg, ok := a.upload(root+"docs/", map[string]string{"mal:nome.txt": "x"}); ok || !strings.Contains(msg, "Nome non válido") && !strings.Contains(msg, "nome non válido") {
		t.Fatalf("nome non válido: %q %v", msg, ok)
	}
	if msg, ok := a.form(root+"?accion=carpeta", url.Values{"nome": {"Arquivo"}}); !ok {
		t.Fatal(msg)
	}
	if msg, ok := a.form(root+"?accion=carpeta", url.Values{"nome": {"Arquivo"}}); ok || !strings.Contains(msg, "Xa existe") {
		t.Fatalf("carpeta repetida: %q", msg)
	}
	if msg, ok := a.form(root+"docs/%C3%B1and%C3%BA.pdf?accion=renomear", url.Values{"nome": {"animal.pdf"}}); !ok {
		t.Fatal(msg)
	}
	if msg, ok := a.form(root+"docs/animal.pdf?accion=mover", url.Values{"destino": {"/Arquivo"}}); !ok {
		t.Fatal(msg)
	}
	if _, err := os.Stat(filepath.Join(e.groups, "equipo", "Arquivo", "animal.pdf")); err != nil {
		t.Fatal(err)
	}
	if msg, ok := a.form(root+"docs/informe%20(2).txt?accion=borrar", nil); !ok || !strings.Contains(msg, "papeleira") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(filepath.Join(e.groups, "equipo", "docs", "informe (2).txt")); err == nil {
		t.Fatal("segue no sitio")
	}
	if p := a.get(root).Body.String(); strings.Contains(p, "stversions") || strings.Contains(p, "papeleira/") {
		t.Fatal("vese a papeleira")
	}

	// Zip.
	rec = a.get(root + "?zip=1")
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if !strings.Contains(strings.Join(names, " "), "equipo/Arquivo/animal.pdf") || strings.Contains(strings.Join(names, " "), ".st") {
		t.Fatalf("zip: %v", names)
	}
}

func TestIsolation(t *testing.T) {
	e := newEnv(t, 1<<20)
	a := e.login(t, "alice", "contrasinal-a")
	bobRoot := resID(t, e, "bob", "outro")
	root := resID(t, e, "alice", "equipo")
	for _, p := range []string{
		bobRoot, bobRoot + "de-bob.txt", "/ficheiros/999/", "/ficheiros/x/",
		root + "..%2f..%2foutro%2fde-bob.txt", root + "%2e%2e/outro/de-bob.txt", root + ".stfolder",
		root + ".stversions/", root + "docs/../../outro/de-bob.txt",
	} {
		rec := a.get(p)
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "privado") {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Body.String()[:min(80, rec.Body.Len())])
		}
		t.Logf("%s → %d %s", p, rec.Code, rec.Header().Get("Location"))
	}
	// Escribir no recurso doutro: 404 e nada no disco.
	rec := a.do(http.MethodPost, bobRoot+"?accion=carpeta", "application/x-www-form-urlencoded", strings.NewReader("nome=x"), nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("carpeta no recurso de bob: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(e.groups, "outro", "x")); err == nil {
		t.Fatal("creou no recurso de bob")
	}
	// Outra orixe: rexeitado.
	rec = a.do(http.MethodPost, root+"?accion=carpeta", "application/x-www-form-urlencoded", strings.NewReader("nome=y"),
		map[string]string{"Origin": "http://malo.example"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("outra orixe: %d", rec.Code)
	}
}

func TestReadOnlyAndLimits(t *testing.T) {
	e := newEnv(t, 1000)
	// alice só le "outro".
	if _, err := e.db.Exec(`INSERT INTO grants (resource_id, subject_type, subject_id, perm)
		SELECT r.id, 'user', u.id, 'read' FROM resources r, users u WHERE r.name = 'outro' AND u.name = 'alice'`); err != nil {
		t.Fatal(err)
	}
	a := e.login(t, "alice", "contrasinal-a")
	ro := resID(t, e, "alice", "outro")
	if !strings.Contains(a.get("/ficheiros/").Body.String(), "só lectura") {
		t.Fatal("non marca só lectura")
	}
	page := a.get(ro).Body.String()
	if !strings.Contains(page, "de-bob.txt") || strings.Contains(page, "accion=subir") || strings.Contains(page, "accion=borrar") {
		t.Fatalf("recurso de só lectura:\n%s", page)
	}
	if msg, ok := a.form(ro+"de-bob.txt?accion=borrar", nil); ok || !strings.Contains(msg, "lectura") {
		t.Fatalf("borrar en só lectura: %q", msg)
	}
	if rec := a.get(ro + "de-bob.txt"); rec.Body.String() != "privado" {
		t.Fatal("non descarga en só lectura")
	}

	root := resID(t, e, "alice", "equipo")
	if msg, ok := a.upload(root, map[string]string{"grande.bin": strings.Repeat("x", 5000)}); ok || !strings.Contains(msg, "máximo") {
		t.Fatalf("subida grande: %q", msg)
	}
	if _, err := os.Stat(filepath.Join(e.groups, "equipo", "grande.bin")); err == nil {
		t.Fatal("gardou a subida grande")
	}
	des, _ := os.ReadDir(filepath.Join(e.groups, "equipo"))
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".syncthing") {
			t.Fatal("quedou un temporal")
		}
	}

	// Desactivada a conta: fóra.
	e.acc.SetEnabled(context.Background(), "alice", false)
	if rec := a.get(root); rec.Code != http.StatusSeeOther {
		t.Fatalf("desactivada: %d", rec.Code)
	}
}
