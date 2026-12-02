package main

// Cliente de pairsrv: o que fará o cliente real (emparellar co código, gardar o
// token, listar e revogar equipos).

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lindae-coop/syncply/internal/pairing"
)

// pairsrvURL é a web de pairsrv. PAIRSRV_URL cámbiaa: make deploytest usa
// https://syncply.localhost (sen SYNCPLY_DEV as cookies son Secure e non se
// envían por http).
var pairsrvURL = cmp.Or(os.Getenv("PAIRSRV_URL"), "http://pairsrv:8080")

type apiError struct {
	Code int
	Msg  string
}

func (e *apiError) Error() string { return fmt.Sprintf("pairsrv %d: %s", e.Code, e.Msg) }

func isStatus(err error, code int) bool {
	var ae *apiError
	return errors.As(err, &ae) && ae.Code == code
}

func pairsrv(ctx context.Context, method, path, token string, in, out any) error {
	var body *bytes.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, pairsrvURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return &apiError{Code: resp.StatusCode, Msg: e.Error}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func waitPairsrv(ctx context.Context) error {
	return waitFor(ctx, "pairsrv dispoñible", func() (bool, error) {
		return pairsrv(ctx, http.MethodGet, "/healthz", "", nil, nil) == nil, nil
	})
}

// --- Código de vinculación -------------------------------------------------
//
// Fai o que fai o usuario: entra na web de pairsrv co seu usuario e
// contrasinal de SFTPGo e le o código que se mostra. A web sempre mostra un
// código aínda non usado.

var (
	codeRe = regexp.MustCompile(`id="code">(\d{6})<`)
	linkRe = regexp.MustCompile(`id="linktext"[^>]*>(syncply1:[A-Za-z0-9_-]+)<`)
)

// devPage entra na web de pairsrv co contrasinal de proba do usuario e
// devolve a páxina (nil se o usuario non está nos datos de proba).
func devPage(ctx context.Context, user string) ([]byte, error) {
	d, err := loadDemo()
	if err != nil {
		return nil, err
	}
	u := d.user(user)
	if u == nil {
		return nil, nil
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	form := url.Values{"user": {u.Name}, "password": {u.Password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pairsrvURL+"/login", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("web de pairsrv: HTTP %d para %s", resp.StatusCode, user)
	}
	// O código está en /vincular (a raíz leva aos ficheiros); ata v0.5.x,
	// na raíz (make deploytest le tamén un servidor v0.5.0).
	b, err := devGet(ctx, hc, "/vincular")
	if isStatus(err, http.StatusNotFound) {
		b, err = devGet(ctx, hc, "/")
	}
	if err != nil {
		return nil, fmt.Errorf("%w para %s", err, user)
	}
	return b, nil
}

// devGet le unha páxina da web de pairsrv coa sesión de hc. Erro se non é
// un 200 ou se redirixe a outra páxina.
func devGet(ctx context.Context, hc *http.Client, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pairsrvURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != path {
		return nil, &apiError{Code: resp.StatusCode, Msg: "web de pairsrv en " + resp.Request.URL.Path}
	}
	return b, nil
}

func devOTP(ctx context.Context, user string) (string, error) {
	b, err := devPage(ctx, user)
	if err != nil {
		return "", err
	}
	if b == nil {
		// Usuario descoñecido: calquera código vale para probar o rexeitamento.
		return "000000", nil
	}
	m := codeRe.FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("web de pairsrv: sen código para %s", user)
	}
	return string(m[1]), nil
}

// cmdBlob amosa o texto de vinculación dun usuario, como o copiaría da web.
func cmdBlob(ctx context.Context, user string) error {
	b, err := devPage(ctx, user)
	if err != nil {
		return err
	}
	var m [][]byte
	if b != nil {
		m = linkRe.FindSubmatch(b)
	}
	if m == nil {
		return fmt.Errorf("web de pairsrv: sen texto de vinculación para %s", user)
	}
	fmt.Println(string(m[1]))
	return nil
}

// cmdOTP amosa o código de vinculación actual para usar a man (p. ex. na web
// de syncply).
func cmdOTP(ctx context.Context, user string) error {
	code, err := devOTP(ctx, user)
	if err != nil {
		return err
	}
	fmt.Printf("%s  (código de vinculación de %s; válido uns 30-60 s)\n", code, user)
	return nil
}

// --- Token do equipo --------------------------------------------------------

func tokenPath(client string) string { return filepath.Join(nodesMount, client, "pairsrv-token") }

func loadToken(client string) (string, error) {
	b, err := os.ReadFile(tokenPath(client))
	if err != nil {
		return "", fmt.Errorf("%s non está emparellado: %w", client, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// --- Ordes ------------------------------------------------------------------

// cmdPair fai o que fará o instalador do cliente: envía usuario + código + o seu
// Device ID a pairsrv e engade o servidor como introducer cos datos da resposta.
func cmdPair(ctx context.Context, client, user, otp string) error {
	cli := node(client)
	cliID, err := cli.MyID(ctx)
	if err != nil {
		return err
	}
	if otp == "" {
		if otp, err = devOTP(ctx, user); err != nil {
			return err
		}
	}
	var resp pairing.PairResponse
	err = pairsrv(ctx, http.MethodPost, "/api/v1/pair", "", pairing.PairRequest{
		User: user, OTP: otp, DeviceID: cliID, DeviceName: client,
	}, &resp)
	if err != nil {
		return err
	}
	if err := os.WriteFile(tokenPath(client), []byte(resp.Token+"\n"), 0o600); err != nil {
		return err
	}
	if err := cli.EnsureDevice(ctx, resp.ServerDeviceID, map[string]any{
		"name":       "servidor",
		"addresses":  resp.ServerAddresses,
		"introducer": true,
	}); err != nil {
		return err
	}
	fmt.Printf("%s emparellado como %s (servidor %s)\n", client, user, short(resp.ServerDeviceID))
	return nil
}

func listDevices(ctx context.Context, client string) ([]pairing.DeviceInfo, error) {
	tok, err := loadToken(client)
	if err != nil {
		return nil, err
	}
	var devs []pairing.DeviceInfo
	err = pairsrv(ctx, http.MethodGet, "/api/v1/devices", tok, nil, &devs)
	return devs, err
}

func cmdDevices(ctx context.Context, client string) error {
	devs, err := listDevices(ctx, client)
	if err != nil {
		return err
	}
	fmt.Printf("equipos vinculados (%d), vistos desde %s:\n", len(devs), client)
	for _, d := range devs {
		cur, conn := "", "desconectado"
		if d.Current {
			cur = " (este)"
		}
		if d.Connected {
			conn = "conectado"
		}
		fmt.Printf("  %-11s %s  %s  alta %s%s\n", d.Name, short(d.ID), conn, d.AddedAt.Format(time.DateTime), cur)
	}
	return nil
}

// cmdRevoke: desde o equipo "from", o usuario revoga o equipo "target" cun
// código de vinculación novo.
func cmdRevoke(ctx context.Context, from, target, user string) error {
	tok, err := loadToken(from)
	if err != nil {
		return err
	}
	// target pode ser un nodo do contorno (st-clientN) ou un Device ID.
	targetID := strings.ToUpper(target)
	if strings.HasPrefix(target, "st-") {
		if targetID, err = node(target).MyID(ctx); err != nil {
			return err
		}
	}
	otp, err := devOTP(ctx, user)
	if err != nil {
		return err
	}
	err = pairsrv(ctx, http.MethodDelete, "/api/v1/devices/"+targetID, tok, map[string]string{"otp": otp}, nil)
	if err == nil {
		fmt.Printf("%s revogou %s\n", from, target)
	}
	return err
}

// pairsrvSetEnabled activa ou desactiva un usuario desde o panel /admin/ de
// pairsrv, co administrador de SFTPGo (importado ao arrancar pairsrv).
func pairsrvSetEnabled(ctx context.Context, user string, enabled bool) error {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	post := func(path string, form url.Values) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, pairsrvURL+path, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := hc.Do(req) // segue a redirección a /admin/
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("panel de pairsrv: %s: HTTP %d", path, resp.StatusCode)
		}
		return b, err
	}
	if _, err := post("/admin/login", url.Values{"user": {os.Getenv("SFTPGO_ADMIN_USER")},
		"password": {os.Getenv("SFTPGO_ADMIN_PASSWORD")}}); err != nil {
		return err
	}
	v := map[bool]string{true: "1", false: "0"}[enabled]
	b, err := post("/admin/users/"+url.PathEscape(user)+"/enabled", url.Values{"enabled": {v}})
	if err != nil {
		return err
	}
	if !bytes.Contains(b, []byte("okmsg")) {
		return fmt.Errorf("panel de pairsrv: non se cambiou %s", user)
	}
	return nil
}

var resourceLinkRe = regexp.MustCompile(`href="(/ficheiros/\d+/)"[^>]*>(?:<svg.*?</svg>)?([^<]+)</a>`)

// pairsrvUpload sobe un ficheiro á raíz do recurso label coa web de
// ficheiros de pairsrv, entrando co contrasinal de proba do usuario.
func pairsrvUpload(ctx context.Context, user, label, name, content string) error {
	d, err := loadDemo()
	if err != nil {
		return err
	}
	u := d.user(user)
	if u == nil {
		return fmt.Errorf("usuario de proba descoñecido: %s", user)
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	do := func(method, path, ctype string, body io.Reader) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, method, pairsrvURL+path, body)
		if err != nil {
			return nil, err
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("web de ficheiros: %s: HTTP %d", path, resp.StatusCode)
		}
		return b, err
	}
	if _, err := do(http.MethodPost, "/login", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"user": {u.Name}, "password": {u.Password}}.Encode())); err != nil {
		return err
	}
	idx, err := do(http.MethodGet, "/ficheiros/", "", nil)
	if err != nil {
		return err
	}
	root := ""
	for _, m := range resourceLinkRe.FindAllSubmatch(idx, -1) {
		if strings.TrimSpace(string(m[2])) == label {
			root = string(m[1])
		}
	}
	if root == "" {
		return fmt.Errorf("web de ficheiros: %s non ten o recurso %s", user, label)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, _ := mw.CreateFormFile("ficheiro", name)
	io.WriteString(w, content)
	mw.Close()
	b, err := do(http.MethodPost, root+"?accion=subir", mw.FormDataContentType(), &buf)
	if err != nil {
		return err
	}
	if !bytes.Contains(b, []byte("okmsg")) {
		return fmt.Errorf("web de ficheiros: a subida non foi ben")
	}
	return nil
}
