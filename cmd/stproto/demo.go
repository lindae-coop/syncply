package main

// Datos de proba (dev/demo.json) e panel de administración de pairsrv: stproto
// crea os grupos e usuarios coma un administrador, no panel /admin/.

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const demoConfig = "dev/demo.json"

type demoData struct {
	Groups []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"groups"`
	Users []demoUser `json:"users"`
}

type demoUser struct {
	Name     string   `json:"name"`
	Password string   `json:"password"`
	Groups   []string `json:"groups"`
}

func loadDemo() (*demoData, error) {
	b, err := os.ReadFile(demoConfig)
	if err != nil {
		return nil, err
	}
	var d demoData
	return &d, json.Unmarshal(b, &d)
}

func (d *demoData) user(name string) *demoUser {
	for i := range d.Users {
		if d.Users[i].Name == name {
			return &d.Users[i]
		}
	}
	return nil
}

// adminPanel é unha sesión no panel /admin/ de pairsrv co administrador de
// PAIRSRV_ADMIN_USER e PAIRSRV_ADMIN_PASSWORD (o inicial de pairsrv).
type adminPanel struct {
	ctx context.Context
	hc  *http.Client
}

var flashRe = regexp.MustCompile(`class="msg (okmsg|errmsg)">([^<]*)<`)

func newAdminPanel(ctx context.Context) (*adminPanel, error) {
	jar, _ := cookiejar.New(nil)
	p := &adminPanel{ctx: ctx, hc: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	b, err := p.post("/admin/login", url.Values{
		"user":     {cmp.Or(os.Getenv("PAIRSRV_ADMIN_USER"), "admin")},
		"password": {os.Getenv("PAIRSRV_ADMIN_PASSWORD")},
	})
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(b, []byte(`action="/admin/logout"`)) {
		return nil, fmt.Errorf("panel de pairsrv: non se puido entrar como administrador")
	}
	return p, nil
}

// post envía un formulario e segue a redirección ao panel.
func (p *adminPanel) post(path string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(p.ctx, http.MethodPost, pairsrvURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.hc.Do(req)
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

// action fai unha acción do panel e devolve a súa mensaxe (erro se non foi ben).
func (p *adminPanel) action(path string, form url.Values) (string, error) {
	b, err := p.post(path, form)
	if err != nil {
		return "", err
	}
	m := flashRe.FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("panel de pairsrv: %s: sen resposta", path)
	}
	if string(m[1]) != "okmsg" {
		return "", fmt.Errorf("panel de pairsrv: %s: %s", path, m[2])
	}
	return string(m[2]), nil
}

// cmdSeed crea no panel os grupos e usuarios de dev/demo.json (os que xa
// existan déixanse coma están).
func cmdSeed(ctx context.Context) error {
	d, err := loadDemo()
	if err != nil {
		return err
	}
	if err := waitPairsrv(ctx); err != nil {
		return err
	}
	p, err := newAdminPanel(ctx)
	if err != nil {
		return err
	}
	exists := func(err error) bool { return err != nil && strings.Contains(err.Error(), "xa existe") }
	for _, g := range d.Groups {
		msg, err := p.action("/admin/groups", url.Values{"name": {g.Name}, "description": {g.Description}})
		if exists(err) {
			msg, err = "xa existe o grupo "+g.Name, nil
		}
		if err != nil {
			return err
		}
		fmt.Println(msg)
	}
	for _, u := range d.Users {
		msg, err := p.action("/admin/users", url.Values{"name": {u.Name},
			"password": {u.Password}, "password2": {u.Password}, "group": u.Groups})
		if exists(err) {
			msg, err = "xa existe o usuario "+u.Name, nil
		}
		if err != nil {
			return err
		}
		fmt.Println(msg)
	}
	return nil
}

// pairsrvSetEnabled activa ou desactiva un usuario desde o panel.
func pairsrvSetEnabled(ctx context.Context, user string, enabled bool) error {
	p, err := newAdminPanel(ctx)
	if err != nil {
		return err
	}
	v := map[bool]string{true: "1", false: "0"}[enabled]
	_, err = p.action("/admin/users/"+url.PathEscape(user)+"/enabled", url.Values{"enabled": {v}})
	return err
}

// cmdFolderID mostra o ID de Syncthing do recurso compartido label (o dun
// grupo creado no panel), lido da BD de pairsrv (./.dev/pairsrv). Os IDs son
// aleatorios: os scripts de proba úsano para aceptar a oferta no cliente.
func cmdFolderID(ctx context.Context, label string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(nodesMount, "pairsrv/syncply.db")+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	var id string
	err = db.QueryRowContext(ctx, `SELECT syncthing_id FROM resources WHERE kind = 'shared' AND name = ?`, label).Scan(&id)
	if err != nil {
		return fmt.Errorf("recurso %s: %w (make fresh?)", label, err)
	}
	fmt.Println(id)
	return nil
}
