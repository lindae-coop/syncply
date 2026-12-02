package webcore

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func cookieReq(rec *httptest.ResponseRecorder) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://srv/", nil)
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	return r
}

func TestSessions(t *testing.T) {
	t.Setenv("SYNCPLY_DEV", "") // o contedor tools tráeo activado
	c := &clock{time.Unix(1_800_000_000, 0)}
	s := NewSessions[string]("proba", "/p/", 10*time.Minute, c.now)
	rec := httptest.NewRecorder()
	if err := s.Start(rec, "alice"); err != nil {
		t.Fatal(err)
	}
	ck := rec.Result().Cookies()[0]
	if ck.Name != "proba" || ck.Path != "/p/" || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || !ck.Secure || len(ck.Value) < 40 {
		t.Fatalf("cookie: %+v", ck)
	}
	r := cookieReq(rec)
	if u, ok := s.Get(r); !ok || u != "alice" {
		t.Fatal(u, ok)
	}

	// Flash: unha vez.
	s.SetFlash(r, true, "feito")
	if m, ok := s.TakeFlash(r); m != "feito" || !ok {
		t.Fatal(m, ok)
	}
	if m, _ := s.TakeFlash(r); m != "" {
		t.Fatal("a mensaxe repítese")
	}

	// Inactividade: cada Get renova; 10 min sen uso pecha.
	c.t = c.t.Add(9 * time.Minute)
	if _, ok := s.Get(r); !ok {
		t.Fatal("caducou antes de tempo")
	}
	c.t = c.t.Add(9 * time.Minute)
	if _, ok := s.Get(r); !ok {
		t.Fatal("Get non renovou")
	}
	c.t = c.t.Add(11 * time.Minute)
	if _, ok := s.Get(r); ok {
		t.Fatal("non caducou")
	}

	// Valid pecha antes; Drop borra a cookie.
	rec = httptest.NewRecorder()
	s.Start(rec, "bob")
	r = cookieReq(rec)
	s.Valid = func(u string, _ time.Time) bool { return u != "bob" }
	if _, ok := s.Get(r); ok {
		t.Fatal("Valid non pechou a sesión")
	}
	s.Valid = nil
	rec = httptest.NewRecorder()
	s.Start(rec, "carol")
	r = cookieReq(rec)
	rec = httptest.NewRecorder()
	s.Drop(rec, r)
	if _, ok := s.Get(r); ok || rec.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("Drop")
	}
	if _, ok := s.Get(httptest.NewRequest(http.MethodGet, "http://srv/", nil)); ok {
		t.Fatal("sesión sen cookie")
	}
}

func TestSecureCookiesInDev(t *testing.T) {
	t.Setenv("SYNCPLY_DEV", "1")
	s := NewSessions[int]("x", "/", time.Minute, time.Now)
	rec := httptest.NewRecorder()
	s.Start(rec, 1)
	if rec.Result().Cookies()[0].Secure {
		t.Fatal("Secure en desenvolvemento")
	}
}

func TestThrottle(t *testing.T) {
	c := &clock{time.Unix(1_800_000_000, 0)}
	th := NewThrottle(3, 5*time.Minute, c.now)
	th.Failed("a")
	th.Failed("a")
	th.Reset("a")
	th.Failed("a")
	th.Failed("a")
	if th.Locked("a") {
		t.Fatal("bloqueado tras Reset")
	}
	th.Failed("a")
	if !th.Locked("a") || th.Locked("b") {
		t.Fatal("bloqueo")
	}
	c.t = c.t.Add(5*time.Minute + time.Second)
	if th.Locked("a") {
		t.Fatal("non se desbloqueou")
	}
}

func TestGuard(t *testing.T) {
	h := Guard(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(204) }))
	for _, c := range []struct {
		method string
		hdr    map[string]string
		want   int
	}{
		{http.MethodGet, map[string]string{"Origin": "http://outro"}, 204},
		{http.MethodPost, nil, 204},
		{http.MethodPost, map[string]string{"Origin": "http://srv"}, 204},
		{http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-origin"}, 204},
		{http.MethodPost, map[string]string{"Origin": "http://outro"}, 403},
		{http.MethodPost, map[string]string{"Origin": "null"}, 403},
		{http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
	} {
		r := httptest.NewRequest(c.method, "http://srv/x", nil)
		for k, v := range c.hdr {
			r.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != c.want {
			t.Errorf("%s %v: %d", c.method, c.hdr, rec.Code)
		}
		hd := rec.Header()
		if hd.Get("Content-Security-Policy") != DefaultCSP || hd.Get("Cache-Control") != "no-store" ||
			hd.Get("X-Frame-Options") != "DENY" || hd.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("cabeceiras: %v", hd)
		}
	}
}

func TestTemplates(t *testing.T) {
	fsys := os.DirFS("testdata")
	plain := MustParseTemplates(fsys, nil, "paxina.html")
	rec := httptest.NewRecorder()
	plain.Render(rec, 200, "paxina", "<ola>")
	b := rec.Body.String()
	for _, want := range []string{"/static/syncply.css", "&lt;ola&gt;", "<svg", "AGPL-3.0", "</html>"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(b, "aviso") || rec.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Error("pe_extra por defecto non baleiro ou tipo incorrecto")
	}
	extra := MustParseTemplates(fsys, map[string]any{"extra": func() string { return "propio" }}, "*.html")
	rec = httptest.NewRecorder()
	extra.Render(rec, 200, "paxina", "x")
	if !strings.Contains(rec.Body.String(), "aviso propio") {
		t.Error("pe_extra non se substitúe")
	}
}
