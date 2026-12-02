// Package webcore é a base común das webs de pairsrv (a dos usuarios, o
// panel /admin/ e, máis adiante, a web de ficheiros e as ligazóns
// públicas): cabeceiras de seguridade e comprobación de orixe (Guard),
// sesións en memoria (Sessions), bloqueo tras intentos fallidos (Throttle) e
// plantillas co deseño común (Templates, internal/brand).
package webcore

import (
	"crypto/rand"
	"encoding/base64"
	"log"
	"net/http"
	"net/url"
	"os"
)

// DevMode: SYNCPLY_DEV=1 (desenvolvemento): permítese http e as cookies van
// sen Secure.
func DevMode() bool { return os.Getenv("SYNCPLY_DEV") == "1" }

// SecureCookies: a web vai por HTTPS (detrás do proxy) agás en desenvolvemento.
func SecureCookies() bool { return !DevMode() }

// RandToken devolve 32 bytes aleatorios en base64url.
func RandToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// DefaultCSP: só recursos propios; o único script é o do botón Copiar (as
// páxinas funcionan sen JS).
const DefaultCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// Guard engade as cabeceiras de seguridade (CSP, nosniff, sen marcos,
// no-store) e rexeita os POST doutra orixe.
func Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		h := rw.Header()
		h.Set("Content-Security-Policy", DefaultCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Non "no-referrer": o navegador enviaría "Origin: null" nos POST.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if r.Method == http.MethodPost && !SameOrigin(r) {
			log.Printf("web: POST %s rexeitado: Origin=%q Sec-Fetch-Site=%q Host=%q",
				r.URL.Path, r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site"), r.Host)
			http.Error(rw, "orixe non permitida", http.StatusForbidden)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// SameOrigin acepta POST sen cabeceiras de orixe (clientes que non son
// navegadores) ou da mesma orixe. Detrás dun proxy, este debe conservar a
// cabeceira Host.
func SameOrigin(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}
