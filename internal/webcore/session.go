package webcore

import (
	"net/http"
	"sync"
	"time"
)

// Sessions garda sesións en memoria (unha cookie HttpOnly, SameSite=Strict
// e Secure agás en desenvolvemento) con caducidade por inactividade e unha
// mensaxe que se mostra unha vez na seguinte páxina (flash). Ao reiniciar o
// servidor péchanse todas.
type Sessions[T any] struct {
	cookie, path string
	idle         time.Duration
	now          func() time.Time
	// Valid (opcional): se devolve false a sesión péchase aínda que non
	// caducase (p. ex. o acceso ao backend caducou).
	Valid func(data T, now time.Time) bool

	mu sync.Mutex
	m  map[string]*entry[T]
}

type entry[T any] struct {
	data    T
	expires time.Time
	flash   string
	flashOK bool
}

// NewSessions: cookie co nome e ruta dados; idle é o tempo sen uso tras o
// que caduca; now, o reloxo (para as probas).
func NewSessions[T any](cookie, path string, idle time.Duration, now func() time.Time) *Sessions[T] {
	return &Sessions[T]{cookie: cookie, path: path, idle: idle, now: now, m: map[string]*entry[T]{}}
}

func (s *Sessions[T]) setCookie(rw http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(rw, &http.Cookie{Name: s.cookie, Value: value, Path: s.path, MaxAge: maxAge,
		HttpOnly: true, Secure: SecureCookies(), SameSite: http.SameSiteStrictMode})
}

// Start abre unha sesión nova con data e envía a cookie.
func (s *Sessions[T]) Start(rw http.ResponseWriter, data T) error {
	tok, err := RandToken()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.m[tok] = &entry[T]{data: data, expires: s.now().Add(s.idle)}
	s.mu.Unlock()
	s.setCookie(rw, tok, 0)
	return nil
}

// lookup devolve a entrada válida da petición (con s.mu collido), limpando
// as caducadas.
func (s *Sessions[T]) lookup(r *http.Request) *entry[T] {
	c, err := r.Cookie(s.cookie)
	if err != nil {
		return nil
	}
	now := s.now()
	for k, e := range s.m {
		if now.After(e.expires) || (s.Valid != nil && !s.Valid(e.data, now)) {
			delete(s.m, k)
		}
	}
	return s.m[c.Value]
}

// Get devolve os datos da sesión da petición e renova a súa caducidade.
func (s *Sessions[T]) Get(r *http.Request) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.lookup(r)
	if e == nil {
		var zero T
		return zero, false
	}
	e.expires = s.now().Add(s.idle)
	return e.data, true
}

// Drop pecha a sesión da petición e borra a cookie.
func (s *Sessions[T]) Drop(rw http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookie); err == nil {
		s.mu.Lock()
		delete(s.m, c.Value)
		s.mu.Unlock()
	}
	s.setCookie(rw, "", -1)
}

// SetFlash garda unha mensaxe para a seguinte páxina da sesión.
func (s *Sessions[T]) SetFlash(r *http.Request, ok bool, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.lookup(r); e != nil {
		e.flash, e.flashOK = msg, ok
	}
}

// TakeFlash devolve e borra a mensaxe pendente.
func (s *Sessions[T]) TakeFlash(r *http.Request) (msg string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.lookup(r); e != nil {
		msg, ok, e.flash = e.flash, e.flashOK, ""
	}
	return msg, ok
}
