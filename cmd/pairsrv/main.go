// pairsrv: o servidor de Syncply. Contas, grupos e recursos (panel
// /admin/), web dos usuarios (ficheiros, código de vinculación, equipos),
// API dos clientes e reconciliación co Syncthing do servidor. Ver
// internal/pairing, internal/accounts e internal/webfiles.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lindae-coop/syncply/internal/accounts"
	"github.com/lindae-coop/syncply/internal/files"
	"github.com/lindae-coop/syncply/internal/pairing"
	"github.com/lindae-coop/syncply/internal/shares"
	"github.com/lindae-coop/syncply/internal/stapi"
	"github.com/lindae-coop/syncply/internal/store"
	"github.com/lindae-coop/syncply/internal/thumbs"
	"github.com/lindae-coop/syncply/internal/webfiles"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "admin-password" {
		if err := adminPassword(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfgPath := flag.String("config", "dev/pairsrv.json", "ficheiro de configuración")
	dbPath := flag.String("db", "", "base de datos (por defecto .dev/pairsrv/syncply.db, ou syncply.db no directorio de -state)")
	// Ata v0.6.x: -state era o state.json (a BD ía no seu directorio) e
	// -hook-listen a API dos avisos de SFTPGo. Acéptanse para que un compose
	// anterior non impida arrancar.
	statePath := flag.String("state", "", "obsoleto: usar -db")
	flag.String("hook-listen", "", "obsoleto: sen efecto")
	listen := flag.String("listen", ":8080", "enderezo de escoita da web e da API dos clientes")
	downloads := flag.String("downloads", "", "directorio cos paquetes do cliente, servidos en /descargas/; baleiro: sen descargas")
	reconcileEvery := flag.Duration("reconcile", time.Minute, "intervalo de reconciliación con Syncthing")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	st := stapi.New("st-server", env("ST_URL", "http://st-server:8384"), os.Getenv("ST_APIKEY"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = st.WaitHealthy(wctx)
	cancel()
	if err != nil {
		log.Fatal(err)
	}
	if cfg.P2P != nil {
		// Descubrimento e relay propios: as súas URL (co Device ID de cada
		// un) engádense ás opcións dos clientes.
		wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		p2p, err := cfg.P2P.ClientOptions(wctx)
		cancel()
		if err != nil {
			log.Fatal(err)
		}
		if cfg.SyncthingOptions == nil {
			cfg.SyncthingOptions = map[string]any{}
		}
		maps.Copy(cfg.SyncthingOptions, p2p)
		log.Printf("P2P: descubrimento %v, escoita %v", p2p["globalAnnounceServers"], p2p["listenAddresses"])
	}
	if len(cfg.ServerSyncthingOptions) > 0 {
		if err := st.PatchOptions(ctx, cfg.ServerSyncthingOptions); err != nil {
			log.Fatalf("serverSyncthingOptions: %v", err)
		}
	}
	if *dbPath == "" {
		*dbPath = ".dev/pairsrv/syncply.db"
		if *statePath != "" {
			*dbPath = filepath.Join(filepath.Dir(*statePath), "syncply.db")
		}
	}
	if err := checkOldState(*dbPath); err != nil {
		log.Fatal(err)
	}
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	states := pairing.SQLStore{DB: db.DB}
	acc, err := accounts.New(db.DB, accounts.Options{GroupsDir: cfg.Admin.GroupsDir})
	if err != nil {
		log.Fatal(err)
	}
	if err := checkDataDir(ctx, acc); err != nil {
		log.Fatal(err)
	}
	if u, p := os.Getenv("PAIRSRV_ADMIN_USER"), os.Getenv("PAIRSRV_ADMIN_PASSWORD"); u != "" {
		created, err := acc.EnsureAdmin(ctx, u, p)
		if err != nil {
			log.Fatalf("PAIRSRV_ADMIN_USER: %v", err)
		}
		if created {
			log.Printf("creado o administrador %q", u)
		}
	}
	svc, err := pairing.NewService(ctx, cfg.Options, acc, st, states)
	if err != nil {
		log.Fatal(err)
	}
	acc.OnChange(svc.RequestReconcile)

	// Reconciliación tras cada cambio de contas (OnChange, panel) e
	// periódica: a periódica cubre as caducidades, un Syncthing reiniciado
	// ou cambios feitos a man.
	go func() {
		for {
			if err := svc.Reconcile(ctx); err != nil && ctx.Err() == nil {
				log.Printf("reconciliación: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-svc.ReconcileRequests():
			case <-time.After(*reconcileEvery):
			}
		}
	}()

	// A API dos clientes en /api/ e /healthz; o resto é a web dos usuarios.
	api := svc.Handler()
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/healthz", api)
	web, err := pairing.NewWeb(svc, acc, cfg.Web)
	if err != nil {
		log.Fatal(err)
	}
	if pairing.DevMode() {
		log.Printf("aviso: modo de desenvolvemento (SYNCPLY_DEV=1): permítese http e as cookies van sen Secure")
	}
	if cfg.Files.Disabled {
		log.Printf("web de ficheiros desactivada (files.disabled)")
	} else {
		fsvc := files.New(st)
		wopts := webfiles.Options{MaxUpload: cfg.Files.MaxUploadMB << 20}
		if cfg.Files.NoThumbnails {
			log.Printf("miniaturas desactivadas (files.noThumbnails)")
		} else {
			// Xunto á BD (o volume do estado), fóra dos recursos.
			dir := filepath.Join(filepath.Dir(*dbPath), "miniaturas")
			if wopts.Thumbs, err = thumbs.New(dir, cfg.Files.ThumbCacheMB<<20); err != nil {
				log.Fatalf("miniaturas: %v", err)
			}
			log.Printf("miniaturas en %s (ata %d MiB)", dir, cfg.Files.ThumbCacheMB)
		}
		// Ligazóns públicas (/p/…), coa súa sección no panel.
		wopts.Shares = shares.New(db.DB, acc.UserResources)
		if !cfg.Admin.Disabled {
			wopts.Admin = web
			web.AdminPage("Ligazóns públicas", webfiles.AdminSharesPath)
		}
		wf := webfiles.New(web.Sessions(), acc.UserResources, fsvc, wopts)
		web.EnableFiles(wf.Register)
		go purgeTrash(ctx, acc, fsvc, time.Duration(cfg.Files.TrashDays)*24*time.Hour)
		go purgeShares(ctx, wopts.Shares)
		log.Printf("web de ficheiros en %s (papeleira: %d días)", webfiles.Prefix, cfg.Files.TrashDays)
	}
	if cfg.Admin.Disabled {
		log.Printf("panel de administración desactivado (admin.disabled)")
	} else {
		web.EnableAdmin(acc.AdminBackend())
		log.Printf("panel de administración en /admin/ (grupos en %s)", cfg.Admin.GroupsDir)
	}
	mux.Handle("/", web.Handler())
	if *downloads != "" {
		mux.Handle("GET /descargas/", http.StripPrefix("/descargas/", filesOnly(http.FileServer(http.Dir(*downloads)))))
	}
	srv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		srv.Shutdown(sctx)
	}()
	log.Printf("pairsrv escoitando en %s", *listen)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

type config struct {
	pairing.Options
	// Opcións que se aplican ao Syncthing do servidor ao arrancar (PATCH
	// /rest/config/options): descubrimento, relays, informes de uso...
	ServerSyncthingOptions stapi.Obj `json:"serverSyncthingOptions,omitempty"`
	// Servidores propios de descubrimento e relay para o P2P dos clientes.
	// A sección "sftpgo" das versións ata v0.6.x ignórase.
	P2P   *pairing.P2POptions `json:"p2p,omitempty"`
	Web   pairing.WebOptions  `json:"web"`
	Admin adminConfig         `json:"admin"`
	Files filesConfig         `json:"files"`
}

// filesConfig é a web de ficheiros (/ficheiros/). Activa por defecto: as
// instalacións anteriores recíbena sen tocar a configuración (pairsrv ten
// que ter montado o disco dos recursos na mesma ruta ca Syncthing).
type filesConfig struct {
	Disabled    bool  `json:"disabled,omitempty"`
	MaxUploadMB int64 `json:"maxUploadMB,omitempty"` // por petición; por defecto 4096
	TrashDays   int   `json:"trashDays,omitempty"`   // días na papeleira; por defecto 30
	// Miniaturas das imaxes (vista en grade): caché no directorio da BD.
	NoThumbnails bool  `json:"noThumbnails,omitempty"`
	ThumbCacheMB int64 `json:"thumbCacheMB,omitempty"` // tamaño máximo da caché; por defecto 256
}

// adminConfig é o panel de administración (/admin/). Activo por defecto; a
// ruta por defecto está no volume de datos de deploy/ e do contorno de
// desenvolvemento (DataDir).
type adminConfig struct {
	Disabled  bool   `json:"disabled,omitempty"`
	HomesDir  string `json:"homesDir,omitempty"`  // sen uso desde v0.6.0 (os usuarios do panel non teñen persoal); acéptase polas configuracións vellas
	GroupsDir string `json:"groupsDir,omitempty"` // recursos dos grupos do panel
}

func loadConfig(path string) (*config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Files.MaxUploadMB <= 0 {
		c.Files.MaxUploadMB = 4096
	}
	if c.Files.TrashDays <= 0 {
		c.Files.TrashDays = 30
	}
	if c.Files.ThumbCacheMB <= 0 {
		c.Files.ThumbCacheMB = 256
	}
	if c.Admin.GroupsDir == "" {
		c.Admin.GroupsDir = DataDir + "/grupos"
	}
	c.Admin.GroupsDir = accounts.MovedDataPath(c.Admin.GroupsDir)
	return &c, nil
}

// DataDir é onde se monta o disco dos recursos (en pairsrv e no Syncthing do
// servidor). Ata v0.6.x era /srv/sftpgo/data: a migración 0004 da BD cambia
// as rutas dos recursos.
const DataDir = accounts.DataDir

// checkOldState impide arrancar cunha BD nova onde hai o estado dunha
// versión ata v0.5.x (state.json): desde v0.7.0 xa non se importa, e
// arrancar baleiro deixaría todos os equipos sen vincular. Hai que pasar
// antes por v0.6.x, que o migra (e o renomea a state.json.migrado).
func checkOldState(dbPath string) error {
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	old := filepath.Join(filepath.Dir(dbPath), "state.json")
	if _, err := os.Stat(old); err != nil {
		return nil
	}
	return fmt.Errorf("%s é dunha versión anterior a v0.6.0 e non hai %s: actualiza primeiro a v0.6.1, que importa as contas de SFTPGo e o estado, e despois a esta", old, dbPath)
}

// checkDataDir para o arranque se hai recursos en DataDir pero o disco non
// está montado alí (un compose de v0.6.x coa imaxe nova): sen isto, a web e
// o Syncthing do servidor non verían os ficheiros.
func checkDataDir(ctx context.Context, acc *accounts.Service) error {
	list, err := acc.AllResources(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if strings.HasPrefix(r.Path, DataDir+"/") {
			if _, err := os.Stat(DataDir); err != nil {
				return fmt.Errorf("os recursos están en %s pero non existe (desde v0.7.0 o disco dos datos móntase en %s, antes /srv/sftpgo/data; ver as notas da versión): %w", DataDir, DataDir, err)
			}
			return nil
		}
	}
	return nil
}

// adminPassword: `pairsrv admin-password [-db RUTA] NOME` crea o
// administrador NOME ou cambia o seu contrasinal, lido da primeira liña da
// entrada estándar. Pódese usar co servizo en marcha.
func adminPassword(args []string) error {
	fs := flag.NewFlagSet("admin-password", flag.ExitOnError)
	dbPath := fs.String("db", ".dev/pairsrv/syncply.db", "base de datos de pairsrv")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("uso: pairsrv admin-password [-db RUTA] NOME < contrasinal")
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	pass := strings.TrimRight(line, "\r\n")
	if len([]rune(pass)) < 8 {
		return errors.New("o contrasinal ten que ter polo menos 8 caracteres")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	acc, err := accounts.New(db.DB, accounts.Options{GroupsDir: "/srv"})
	if err != nil {
		return err
	}
	if err := acc.SetAdminPassword(ctx, fs.Arg(0), pass); err != nil {
		return err
	}
	fmt.Printf("Gardado o contrasinal do administrador %s.\n", fs.Arg(0))
	return nil
}

// purgeTrash baleira cada día o que leva máis de maxAge nas papeleiras dos
// recursos.
func purgeTrash(ctx context.Context, acc *accounts.Service, fsvc *files.Service, maxAge time.Duration) {
	for {
		list, err := acc.AllResources(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("papeleira: %v", err)
		}
		for _, r := range list {
			n, err := fsvc.PurgeTrash(files.Resource{Path: r.Path}, maxAge)
			if err != nil {
				log.Printf("papeleira de %s: %v", r.SyncthingID, err)
			} else if n > 0 {
				log.Printf("papeleira de %s: borrados %d elementos antigos", r.SyncthingID, n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

// filesOnly non deixa listar directorios.
// downloadWriteTimeout substitúe o WriteTimeout do servidor (30 s) nas
// descargas: os paquetes miden decenas de MB e nunha conexión lenta non
// chegan a tempo.
const downloadWriteTimeout = 30 * time.Minute

// filesOnly serve só ficheiros (sen listaxes de directorio). Cache-Control:
// no-cache obriga a navegadores e proxies a preguntar antes de reutilizar
// unha copia: os nomes non levan a versión e update.json cambia con cada
// versión (cun ETag/Last-Modified igual, a resposta é un 304 sen datos).
func filesOnly(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadWriteTimeout))
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// purgeShares borra cada día as ligazóns públicas caducadas ou revogadas hai
// máis de 30 días.
func purgeShares(ctx context.Context, sh *shares.Service) {
	for {
		if n, err := sh.Purge(ctx, 30*24*time.Hour); err != nil && ctx.Err() == nil {
			log.Printf("ligazóns: limpeza: %v", err)
		} else if n > 0 {
			log.Printf("ligazóns: borradas %d caducadas ou revogadas", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
