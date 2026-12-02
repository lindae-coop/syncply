// pairsrv: servizo de emparellamento de equipos co servidor Syncthing. O
// usuario entra na súa web co usuario e contrasinal de SFTPGo, ve alí un
// código de vinculación (TOTP xerado por pairsrv) e introdúceo no cliente.
// Ver internal/pairing e internal/sftpgo.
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
	"github.com/lindae-coop/syncply/internal/sftpgo"
	"github.com/lindae-coop/syncply/internal/stapi"
	"github.com/lindae-coop/syncply/internal/store"
	"github.com/lindae-coop/syncply/internal/webfiles"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "admin-password" {
		if err := adminPassword(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "setup-sftpgo" {
		if err := setupSFTPGo(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfgPath := flag.String("config", "dev/pairsrv.json", "ficheiro de configuración")
	statePath := flag.String("state", ".dev/pairsrv/state.json", "estado das versións ata v0.5.x: impórtase á BD e renoméase a *.migrado")
	dbPath := flag.String("db", "", "base de datos; baleiro: syncply.db no directorio de -state")
	listen := flag.String("listen", ":8080", "enderezo de escoita da web e da API dos clientes")
	hookListen := flag.String("hook-listen", "", "enderezo da API interna para SFTPGo (token en PAIRSRV_HOOK_TOKEN); baleiro: desactivada")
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
		*dbPath = filepath.Join(filepath.Dir(*statePath), "syncply.db")
	}
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	states := pairing.SQLStore{DB: db.DB}
	if err := pairing.ImportJSONState(ctx, *statePath, states); err != nil {
		log.Fatal(err)
	}
	acc, err := accounts.New(db.DB, accounts.Options{GroupsDir: cfg.Admin.GroupsDir})
	if err != nil {
		log.Fatal(err)
	}
	if err := importSFTPGo(ctx, cfg.SFTPGo, acc); err != nil {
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

	if *hookListen != "" {
		token := os.Getenv("PAIRSRV_HOOK_TOKEN")
		if len(token) < 16 {
			log.Fatal("PAIRSRV_HOOK_TOKEN: fai falta un token de polo menos 16 caracteres")
		}
		hook := &http.Server{Addr: *hookListen, Handler: svc.HookHandler(token), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			<-ctx.Done()
			hook.Close()
		}()
		go func() {
			log.Printf("API interna escoitando en %s", *hookListen)
			if err := hook.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatal(err)
			}
		}()
	}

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
		wf := webfiles.New(web.Sessions(), acc.UserResources, fsvc, webfiles.Options{MaxUpload: cfg.Files.MaxUploadMB << 20})
		web.EnableFiles(wf.Register)
		go purgeTrash(ctx, acc, fsvc, time.Duration(cfg.Files.TrashDays)*24*time.Hour)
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
	P2P    *pairing.P2POptions `json:"p2p,omitempty"`
	SFTPGo sftpgo.Config       `json:"sftpgo"`
	Web    pairing.WebOptions  `json:"web"`
	Admin  adminConfig         `json:"admin"`
	Files  filesConfig         `json:"files"`
}

// filesConfig é a web de ficheiros (/ficheiros/). Activa por defecto: as
// instalacións anteriores recíbena sen tocar a configuración (pairsrv ten
// que ter montado o disco dos recursos na mesma ruta ca Syncthing).
type filesConfig struct {
	Disabled    bool  `json:"disabled,omitempty"`
	MaxUploadMB int64 `json:"maxUploadMB,omitempty"` // por petición; por defecto 4096
	TrashDays   int   `json:"trashDays,omitempty"`   // días na papeleira; por defecto 30
}

// adminConfig é o panel de administración (/admin/). Activo por defecto; as
// rutas por defecto están no volume de datos de SFTPGo de deploy/ e do
// contorno de desenvolvemento.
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
	if c.Admin.GroupsDir == "" {
		c.Admin.GroupsDir = "/srv/sftpgo/data/grupos"
	}
	return &c, nil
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

// importSFTPGo pasa as contas de SFTPGo a Syncply unha soa vez (instalacións
// ata v0.5.x). Sen sección sftpgo, ou xa importado, non fai nada. Se SFTPGo
// aínda non ten contas non se marca, e inténtase de novo no seguinte
// arranque.
func importSFTPGo(ctx context.Context, cfg sftpgo.Config, acc *accounts.Service) error {
	if cfg.DB == "" {
		return nil
	}
	if rec, err := acc.Imported(ctx, "sftpgo"); err != nil || rec != nil {
		return err
	}
	if empty, err := acc.Empty(ctx); err != nil || !empty {
		if err == nil {
			log.Printf("aviso: xa hai contas en Syncply; non se importa SFTPGo")
		}
		return err
	}
	dir, err := sftpgo.Open(cfg)
	if err != nil {
		return err
	}
	defer dir.Close()
	wctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	err = waitSFTPGo(wctx, dir)
	cancel()
	if err != nil {
		return fmt.Errorf("importando SFTPGo (%s): %w", cfg.DB, err)
	}
	data, err := dir.Export(ctx)
	if err != nil {
		return fmt.Errorf("lendo SFTPGo: %w", err)
	}
	if len(data.Users) == 0 && len(data.Groups) == 0 {
		log.Printf("SFTPGo aínda non ten usuarios nin grupos: non se importa (volverase mirar no seguinte arranque)")
		return nil
	}
	rec, err := acc.Import(ctx, data)
	if err != nil {
		return fmt.Errorf("importando SFTPGo: %w", err)
	}
	log.Printf("importado SFTPGo: %d usuarios, %d grupos, %d recursos, %d administradores; %d avisos",
		rec.Users, rec.Groups, rec.Resources, rec.Admins, len(rec.Report))
	for _, r := range rec.Report {
		log.Printf("importación: %s", r)
	}
	return nil
}

// waitSFTPGo agarda a que SFTPGo cree a súa BD (primeiro arranque).
func waitSFTPGo(ctx context.Context, dir *sftpgo.Directory) error {
	for {
		err := dir.CheckSchema(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(2 * time.Second):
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

// setupSFTPGo crea en SFTPGo o grupo primario syncthing e a regra de eventos
// que avisa a pairsrv. Credenciais de administrador en SFTPGO_ADMIN_USER e
// SFTPGO_ADMIN_PASSWORD; o token do aviso, en PAIRSRV_HOOK_TOKEN.
func setupSFTPGo(args []string) error {
	fs := flag.NewFlagSet("setup-sftpgo", flag.ExitOnError)
	cfgPath := fs.String("config", "dev/pairsrv.json", "ficheiro de configuración (usa sftpgo.apiURL)")
	hookURL := fs.String("hook-url", "http://pairsrv:8081/internal/v1/sync", "URL coa que SFTPGo chega á API interna de pairsrv (-hook-listen)")
	fs.Parse(args)
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	user, pass, token := os.Getenv("SFTPGO_ADMIN_USER"), os.Getenv("SFTPGO_ADMIN_PASSWORD"), os.Getenv("PAIRSRV_HOOK_TOKEN")
	if user == "" || pass == "" {
		return errors.New("faltan SFTPGO_ADMIN_USER e SFTPGO_ADMIN_PASSWORD")
	}
	if len(token) < 16 {
		return errors.New("PAIRSRV_HOOK_TOKEN: fai falta un token de polo menos 16 caracteres")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var admin *sftpgo.Admin
	for { // SFTPGo pode estar arrancando
		if admin, err = sftpgo.NewAdmin(ctx, cfg.SFTPGo.APIURL, user, pass); err == nil || sftpgo.IsStatus(err, http.StatusUnauthorized) {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		return err
	}
	if err := admin.Setup(ctx, *hookURL, token, log.Printf); err != nil {
		return err
	}
	log.Printf("SFTPGo listo. Pon %q como grupo PRIMARIO de cada usuario que sincronice.", sftpgo.SyncthingGroup)
	return nil
}
