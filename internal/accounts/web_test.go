package accounts

// Proba de integración: o panel /admin/ e a web dos usuarios de pairing
// funcionando sobre accounts (sen SFTPGo), ata a configuración de Syncthing.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/stapi"
)

const (
	srvID = "SERVERA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA"
	devB1 = "BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBB2"
)

type fakeST struct{ devices, folders map[string]stapi.Obj }

func (f *fakeST) MyID(context.Context) (string, error) { return srvID, nil }
func (f *fakeST) Devices(context.Context) ([]stapi.Obj, error) {
	var out []stapi.Obj
	for _, d := range f.devices {
		out = append(out, d)
	}
	return out, nil
}
func (f *fakeST) EnsureDevice(_ context.Context, id string, p stapi.Obj) error {
	f.devices[id] = stapi.Obj{"deviceID": id}
	return nil
}
func (f *fakeST) DeleteDevice(_ context.Context, id string) error { delete(f.devices, id); return nil }
func (f *fakeST) EnsureFolder(_ context.Context, id string, p stapi.Obj) error {
	f.folders[id] = p
	return nil
}
func (f *fakeST) DeleteFolder(_ context.Context, id string) error {
	if _, ok := f.folders[id]; !ok {
		return stapi.ErrNotFound
	}
	delete(f.folders, id)
	return nil
}
func (f *fakeST) Connections(context.Context) (map[string]stapi.Connection, error) {
	return map[string]stapi.Connection{}, nil
}
func (f *fakeST) DeviceStats(context.Context) (map[string]stapi.DeviceStats, error) {
	return map[string]stapi.DeviceStats{}, nil
}

// shared devolve as etiquetas das carpetas compartidas co equipo dev.
func (f *fakeST) shared(dev string) []string {
	var out []string
	for _, folder := range f.folders {
		for _, d := range folder["devices"].([]stapi.Obj) {
			if d["deviceID"] == dev {
				out = append(out, folder["label"].(string))
			}
		}
	}
	slices.Sort(out)
	return out
}

func send(h http.Handler, method, path string, form url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(method, "http://srv"+path, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

var codeRe = regexp.MustCompile(`id="code">(\d{6})<`)

func TestPanelAndWebOverAccounts(t *testing.T) {
	ctx := context.Background()
	t.Setenv("SYNCPLY_DEV", "1")
	e := newEnv(t)
	st := &fakeST{devices: map[string]stapi.Obj{srvID: {"deviceID": srvID}}, folders: map[string]stapi.Obj{}}
	svc, err := pairing.NewService(ctx, pairing.Options{ServerAddresses: []string{"tcp://srv:22000"}, MaxDevicesPerUser: 2},
		e.s, st, pairing.SQLStore{DB: e.db.DB})
	if err != nil {
		t.Fatal(err)
	}
	e.s.OnChange(svc.RequestReconcile)
	w, err := pairing.NewWeb(svc, e.s, pairing.WebOptions{PublicURL: "http://srv"})
	if err != nil {
		t.Fatal(err)
	}
	w.EnableAdmin(e.s.AdminBackend())
	h := w.Handler()
	reconcile := func() {
		t.Helper()
		if err := svc.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Primeiro arranque: o administrador inicial.
	if _, err := e.s.EnsureAdmin(ctx, "admin", "admin-segredo"); err != nil {
		t.Fatal(err)
	}
	rec := send(h, http.MethodPost, "/admin/login", url.Values{"user": {"admin"}, "password": {"admin-segredo"}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login de admin: %d %s", rec.Code, rec.Body)
	}
	admin := rec.Result().Cookies()
	// adminTry fai unha operación do panel e devolve a mensaxe de erro que
	// mostra ("" se foi ben).
	errRe := regexp.MustCompile(`class="msg errmsg">([^<]*)<`)
	adminTry := func(path string, form url.Values) string {
		t.Helper()
		rec := send(h, http.MethodPost, path, form, admin)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		page := send(h, http.MethodGet, "/admin/", nil, admin).Body.String()
		if !strings.Contains(page, "okmsg") && !strings.Contains(page, "errmsg") {
			t.Fatalf("%s: sen mensaxe", path)
		}
		if m := errRe.FindStringSubmatch(page); m != nil {
			return strings.ToLower(m[1])
		}
		return ""
	}
	adminPost := func(path string, form url.Values) {
		t.Helper()
		if msg := adminTry(path, form); msg != "" {
			t.Fatalf("%s: %s", path, msg)
		}
	}

	adminPost("/admin/groups", url.Values{"name": {"equipo"}, "description": {"O equipo"}})
	adminPost("/admin/groups", url.Values{"name": {"contas"}})
	if msg := adminTry("/admin/groups", url.Values{"name": {"contas"}}); !strings.Contains(msg, "xa existe") {
		t.Fatalf("grupo repetido: %q", msg)
	}
	adminPost("/admin/users", url.Values{"name": {"bob"}, "password": {"contrasinal-bob"},
		"password2": {"contrasinal-bob"}, "group": {"equipo", "contas"}})
	page := send(h, http.MethodGet, "/admin/", nil, admin).Body.String()
	for _, want := range []string{"Usuarios (1)", "bob", "equipo", "contas", "/srv/datos/grupos/equipo",
		`<svg viewBox="0 0 24 24"`, "</html>"} {
		if !strings.Contains(page, want) {
			t.Fatalf("o panel non mostra %q", want)
		}
	}
	if strings.Contains(page, "SFTPGo") {
		t.Fatal("o panel aínda menciona SFTPGo")
	}
	reconcile()

	// bob entra na web, ve os seus recursos e vincula un equipo.
	rec = send(h, http.MethodPost, "/login", url.Values{"user": {"bob"}, "password": {"contrasinal-bob"}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login de bob: %d %s", rec.Code, rec.Body)
	}
	bob := rec.Result().Cookies()
	page = send(h, http.MethodGet, "/vincular", nil, bob).Body.String()
	m := codeRe.FindStringSubmatch(page)
	eq := send(h, http.MethodGet, "/equipos", nil, bob).Body.String()
	if m == nil || !strings.Contains(eq, "<li>equipo</li>") || !strings.Contains(eq, "<li>contas</li>") {
		t.Fatalf("web de bob:\n%s\n%s", page, eq)
	}
	if _, err := svc.Pair(ctx, pairing.PairRequest{User: "bob", OTP: m[1], DeviceID: devB1, DeviceName: "portátil"}); err != nil {
		t.Fatal(err)
	}
	if got := st.shared(devB1); !slices.Equal(got, []string{"contas", "equipo"}) {
		t.Fatalf("compartido co equipo de bob: %v", got)
	}

	// Quitalo dun grupo deixa de compartir ese recurso.
	adminPost("/admin/users/bob/groups", url.Values{"group": {"equipo"}})
	reconcile()
	if got := st.shared(devB1); !slices.Equal(got, []string{"equipo"}) {
		t.Fatalf("tras quitar contas: %v", got)
	}

	// Cambiar o contrasinal desde o panel.
	adminPost("/admin/users/bob/password", url.Values{"password": {"outro-contrasinal"}, "password2": {"outro-contrasinal"}})
	if rec := send(h, http.MethodPost, "/login", url.Values{"user": {"bob"}, "password": {"contrasinal-bob"}}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("o contrasinal vello segue valendo: %d", rec.Code)
	}

	// Borrar o usuario quita o equipo do Syncthing do servidor.
	// Desactivar e activar: o equipo perde e recupera o acceso sen vincular.
	adminPost("/admin/users/bob/enabled", url.Values{"enabled": {"0"}})
	reconcile()
	if got := st.shared(devB1); len(got) != 0 {
		t.Fatalf("bob desactivado segue sincronizando: %v", got)
	}
	if rec := send(h, http.MethodPost, "/login", url.Values{"user": {"bob"}, "password": {"outro-contrasinal"}}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bob desactivado entra na web: %d", rec.Code)
	}
	if !strings.Contains(send(h, http.MethodGet, "/admin/", nil, admin).Body.String(), "desactivado") {
		t.Fatal("o panel non mostra que bob está desactivado")
	}
	adminPost("/admin/users/bob/enabled", url.Values{"enabled": {"1"}})
	reconcile()
	if got := st.shared(devB1); !slices.Equal(got, []string{"equipo"}) {
		t.Fatalf("bob reactivado: %v", got)
	}
	if msg := adminTry("/admin/users/bob/enabled", url.Values{"enabled": {"x"}}); msg == "" {
		t.Fatal("aceptou un valor non válido")
	}

	if msg := adminTry("/admin/groups/equipo/delete", url.Values{"confirm": {"equipo"}}); !strings.Contains(msg, "membros") {
		t.Fatalf("borrar un grupo con membros: %q", msg)
	}
	if msg := adminTry("/admin/users", url.Values{"name": {"bob"}, "password": {"contrasinal-x"},
		"password2": {"contrasinal-x"}}); !strings.Contains(msg, "xa existe") {
		t.Fatalf("usuario repetido: %q", msg)
	}
	adminPost("/admin/users/bob/delete", url.Values{"confirm": {"bob"}})
	reconcile()
	if _, ok := st.devices[devB1]; ok {
		t.Fatal("o equipo de bob segue no servidor")
	}
	adminPost("/admin/groups/equipo/delete", url.Values{"confirm": {"equipo"}})
	reconcile()
	if len(st.folders) != 0 {
		t.Fatalf("carpetas que sobran: %v", st.folders)
	}
}
