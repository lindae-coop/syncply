# Plan: Syncply sen SFTPGo

**Decisión do usuario (2026-12-02):** pairsrv substitúe SFTPGo e pasa a ser o servidor completo: contas, grupos, recursos, web de ficheiros e, máis adiante, outras funcións. Descarta o fork de [PLAN-SFTPGO.md](PLAN-SFTPGO.md). Requisito: **a arquitectura ten que facilitar ampliacións futuras.**

O cliente `syncply` e a API pairsrv ↔ cliente non cambian. Os IDs de carpeta (`sftpgo-home-<usuario>`, `sftpgo-folder-<nome>`) consérvanse, así que ningún equipo ten que vincular de novo.

Estimación: **base 13–19 d** + miniaturas 2–3 d + previsualización 1,5–2,5 d + editor 2–3 d + ligazóns públicas 3–4 d.

## Onde o deixamos (2026-12-03)

**Feitos os pasos 1–7.** Publicadas a **v0.6.0** (sen SFTPGo) e a **v0.6.1** (corrixe un bucle de redireccións en carpetas con espazos ou acentos na web de ficheiros), e **aplicadas no servidor da cooperativa** (o usuario, 2026-12-03: «parece que todo vai ben»). O stack do hosting segue `stacks/syncply/ACTUALIZAR-v0.6.0.md` (repo `hosting-podman`).

**v0.7.0 publicada e aplicada no servidor da cooperativa (2026-12-03):** quita a importación e todo o que quedaba de SFTPGo (decisión do usuario: o servidor da cooperativa xa está na v0.6.x e non hai máis instalacións). Ver «v0.7.0» no paso 7.

**Paso 8 feito e publicado na v0.8.0 e aplicado no servidor da cooperativa (2026-12-05):** previsualización, editor, miniaturas e ligazóns públicas (ver o paso 8). `/security-review` sen achados; `make deploytest` (agora desde v0.7.0, con ligazón pública) correcto.

**Melloras da web de ficheiros (2026-12-07; publicadas na v0.8.1 e v0.8.2, sen `make deploytest`; pendente aplicalas no servidor):** máis ancha (sen tarxeta en pantallas pequenas, 76rem nas grandes), ruta nunha liña desprazable que empeza polo final (só CSS: `row-reverse`), accións nunha liña, nomes longos desprazables, pé debaixo da pantalla, grade de 3 columnas en móbil, «Levar á papeleira» na páxina do ficheiro e previsualización de SVG (só nun `<img>`; o bruto sempre como descarga e en sandbox, ata 2 MB; na grade, o propio SVG enteiro sobre fondo de cadros, v0.8.2). **Sen publicar (2026-12-22):** PDF en `<object type="application/pdf">` no canto de `<iframe>`: Chrome e Brave en Android (sen visor) mostraban unha páxina de erro; agora un aviso, e nin piden o ficheiro (reproducido en Chromium sen visor con Puppeteer; Firefox usa pdf.js tamén en `<object>`). Reprodución de vídeo comprobada polo usuario.

**Markdown (feito 2026-12-22, sen publicar):** previsualización renderizada (`view.Markdown`, goldmark v1.8.8 + GFM; ligazóns relativas por `Resolver`: imaxes a `?bruto=1` só se son de tipo imaxe, carpetas á listaxe, ficheiros á súa páxina; IDs `md-*`; nas ligazóns públicas as relativas quedan como texto) con «Ver o código»/«Ver formatado» (`?fonte=1`), e resaltado no editor (`internal/webfiles/static/editor.js`, `/static/editor.js`; só `.md`/`.markdown`, ata 200 000 caracteres; copia as medidas do `textarea`). Verificado: `make test` (probas en `view/markdown_test.go` e `TestMarkdownPage`) e en Chromium con Puppeteer (vista clara/escura e móbil, aliñamento exacto co texto do textarea ao principio e desprazado ao final, gardar co resaltado activo). Sen verificar: Firefox e Safari, e móbiles con teclado en pantalla. A avaliación orixinal:

**Avaliación (pedido polo usuario, 2026-12-07): Markdown.**
- **Previsualización renderizada** no canto do código, con ligazón «Ver o código» (`?fonte=1`, sen JS). Biblioteca: **goldmark** (Go puro, MIT; `licenzas.sh` engade a licenza) con GFM (táboas, riscado, listas de tarefas). Seguridade: sen `WithUnsafe` (o HTML en bruto omítese), goldmark descarta URL perigosas e a CSP da páxina (`script-src 'self'`, `img-src 'self'`) protexe por riba. Reescribir as ligazóns relativas percorrendo a AST: imaxes → `…/foto.png?bruto=1` (senón cargarían a páxina HTML do ficheiro), outros ficheiros → a súa páxina, sempre con `link()` (non se sae do recurso); as imaxes externas quedan bloqueadas pola CSP (privacidade). Estilos para táboas, citas e código dentro de `.vista`. Opcional: tamén nas ligazóns públicas.
- **Resaltado de sintaxe ao editar:** recomendado unha **superposición propia** (`<pre>` resaltado debaixo do `<textarea>` transparente, sincronizados por JS, ~150 liñas, tokenizador por expresións regulares: cabeceiras, énfase, código, ligazóns, listas, citas). Mellora progresiva: sen JS segue o `textarea`; cumpre `script-src 'self'`. Coidado coas métricas da fonte e o desprazamento; con ficheiros grandes (límite 1 MiB) agardar antes de resaltar ou desactivalo por riba de ~200 KB. Descartados: CodeMirror 6 (require *bundle* npm, contra o contorno sen instalar nada) e `contenteditable`.
- Orde proposta: primeiro a previsualización, despois o resaltado. Verificar con capturas de Chromium e Puppeteer para o editor.

**Seguinte:** limpeza no servidor desde o 2026-12-10 (`podman volume rm syncply_sftpgo`, `rm -r ~/syncply-antes-v0.7.0`), os pendentes menores.

**Pendentes menores apuntados nos pasos:** restaurar desde a papeleira na web; `LICENZAS.txt` de pairsrv (rexenérase ao compilar, agora con `x/crypto`); proba de subida de 1 GB cun servidor con pouca memoria; pasar a web do cliente a `webcore` (opcional).

**Despois:** paso 9 (WebDAV, opcional).

**Contorno de desenvolvemento:** sen SFTPGo; `make demo`/`make fresh` crean as contas de `dev/demo.json` no panel (`stproto seed`). Como borran `.dev`, antes de probar copiar o contorno con `podman unshare cp -a .dev <copia>` e restauralo despois. No `.dev` do usuario o contrasinal de alice cambiouse no panel (non é o de proba); bob si ten o de proba.

## Arquitectura

### Principios

1. **Un núcleo de dominio sen HTTP.** Todo o que fan a web, WebDAV ou as ligazóns públicas pasa por operacións en Go (`files.Service`, `accounts.Service`). Unha interface nova (API REST, WebDAV, app móbil) é só un adaptador máis.
2. **Unha soa BD SQLite** (`modernc.org/sqlite`, sen CGO, xa é dependencia) con **migracións numeradas embebidas** (`internal/store/migrations/NNNN_*.sql` + táboa `schema_version`). Cada ampliación engade a súa migración. É o mecanismo que esixe a regra «migracións entre versións».
3. **As costuras actuais mantéñense:** `pairing.Directory`, `pairing.PasswordChecker` e `pairing.AdminBackend` xa illan a SFTPGo. A nova implementación substitúe `internal/sftpgo` sen tocar `pairing.Service`.
4. **Avisos en proceso:** os cambios de contas e recursos chaman a `Service.RequestReconcile()` (bus de eventos interno, `internal/events`). Desaparece o xestor de eventos HTTP e chegan tamén os cambios de recursos, que en SFTPGo non chegaban.
5. **Rexistros para os formatos:** miniaturas, previsualizacións e editores rexístranse por tipo (ver «Visores»). Un formato novo é un ficheiro novo, sen tocar a web.
6. **Todo acceso ao disco pasa por `os.Root`** (un por recurso), para non saír nunca da raíz, tampouco por ligazóns simbólicas.

### Paquetes

| Paquete | Responsabilidade |
|---|---|
| `internal/store` | Abre a BD, aplica as migracións, transaccións. Sen lóxica de dominio |
| `internal/accounts` | Usuarios, grupos, recursos, concesións, contrasinais (argon2id; verifica bcrypt/argon2id importados e rehashéaos ao entrar), administradores, límite de intentos. Implementa `Directory`, `PasswordChecker` e `AdminBackend`. Interface `Authenticator` para engadir OIDC/LDAP no futuro |
| `internal/files` | Operacións sobre un recurso: listar, ler (con Range), escribir atómico, crear carpeta, renomear, mover á papeleira. Filtro único dos ficheiros internos de Syncthing. Despois de cada escritura, `POST /rest/db/scan?folder=…&sub=…` (propagación en ~1 s, sen esperar polo `fsWatcherDelayS`) |
| `internal/files/view` | Rexistro de visores: `Thumbnailer`, `Previewer`, `Editor` (ver abaixo) |
| `internal/shares` | Ligazóns públicas (ver avaliación) |
| `internal/webcore` | Sesións, CSRF/`Origin`, render de modelos, cabeceiras de seguridade, `internal/brand`. Sae de `internal/pairing/web.go` e é común á web de usuarios, ao panel e ás ligazóns públicas |
| `internal/webfiles` | Web de ficheiros (HTML no servidor, sen JS obrigatorio, coma a web do cliente) |
| `internal/pairing` | Vinculación, equipos, reconciliación (non cambia agás a orixe dos datos) e a web do código, que pasa a ser unha sección máis da web de usuario |
| `internal/sftpgo` | Só o **importador** (lectura en só lectura da BD de SFTPGo). Desaparece cando xa non se soporte a actualización desde v0.5.x |
| `internal/webdav` (opcional) | Adaptador `golang.org/x/net/webdav.FileSystem` sobre `files.Service` |

### Modelo de datos (primeira migración)

- `users`: `id`, `name` (único), `password_hash`, `disabled`, `expires_at`, `web_allowed`, `created_at`.
- `admins`: `name`, `password_hash`. Substitúen as credenciais do admin de SFTPGo no panel.
- `groups`: `id`, `name`, `description`.
- `group_members`: `group_id`, `user_id`.
- `resources`: `id`, `name`, `path` (absoluta no disco), `syncthing_id` (único e estable; os importados conservan o actual e os novos levan `syncply-<aleatorio>`), `kind` (`home`/`shared`).
- `grants`: `resource_id`, `subject_type` (`user`/`group`), `subject_id`, `perm` (`read`/`write`). Hoxe só se usa `write` por grupo e `write` do persoal. Con `read` quedaría preparado un recurso só web, sen Syncthing, se algún día se quere.
- `pairing_users`, `devices`: o actual `state.json` (segredo TOTP, último contador, bloqueos, equipos e tokens). `state.json` impórtase unha vez e renoméase a `state.json.migrado`.
- `shares`, `shares_access`: ver «Ligazóns públicas».
- `settings`: clave/valor para opcións que cambia o admin desde o panel (p. ex. caducidade máxima das ligazóns).

**Regra de oferta en Syncthing:** un usuario activo con `web_allowed` recibe os recursos nos que ten `write`. É a decisión actual, pero xa sen a lóxica de subrutas de SFTPGo.

### Ficheiros internos e papeleira

- **Ocultos sempre**, en cada compoñente da ruta: `.stfolder`, `.stversions`, `.stignore`, `.syncthing.*.tmp`, `~syncthing~*`. Os `*.sync-conflict-*` vense, cunha marca.
- **Escritura atómica:** temporal `.syncthing.<nome>.tmp` no mesmo directorio e `rename`. Syncthing ignora os seus propios temporais (*verificar en 2.1.7*).
- **Papeleira propia.** O que borra ou sobrescribe a web móvese a `<datos>/.papeleira/<recurso>/…`, no mesmo sistema de ficheiros e fóra do recurso, e púrgase despois de N días. Motivo: o versionado de Syncthing do servidor só garda as versións que chegan doutros equipos, non os cambios locais. Sen papeleira, un borrado desde a web sería irreversible e propagaríase a todos os equipos.

### Dominios

- `nube.*` (antes SFTPGo) pasa a ser a web de usuario: ficheiros, código de vinculación e equipos. Tamén serve as ligazóns públicas.
- `syncply.*` segue servindo a API dos clientes, o descubrimento e o relay. Os textos de vinculación xa emitidos seguen valendo.
- Un único proceso pairsrv con rutas por `Host`, ou ambos dominios co mesmo contido: decidir no paso 6.

## Avaliacións das funcionalidades

### 1. Miniaturas — **si, para imaxes comúns (2–3 d)**

- **Formatos sen CGO:** JPEG, PNG e GIF (biblioteca estándar) e WebP e BMP (`golang.org/x/image`). Redimensionado con `x/image/draw` (`ApproxBiLinear`, rápido abonda para 256 px).
- **Orientación EXIF:** a biblioteca estándar non a aplica. Hai que ler a etiqueta 0x0112 cun lector mínimo propio (~60 liñas) para que as fotos do móbil non saian xiradas.
- **Servidor pequeno:**
  - antes de descodificar, `image.DecodeConfig` e rexeitar se pasa de 50 Mpx: evita as bombas de descompresión, e unha foto de 48 Mpx en RGBA son ~190 MB;
  - semáforo de 1–2 xeracións simultáneas;
  - xeración só cando se pide.
- **Caché fóra dos recursos:** `<estado>/miniaturas/<sha256(syncthing_id, ruta, tamaño, mtime)>.jpg`. Dentro dun recurso, Syncthing sincronizaría a caché. Purga por tamaño total (LRU por data de acceso).
- **Fóra de momento:**
  - HEIC (fotos de iPhone): non hai descodificador en Go puro; necesita libheif (CGO) ou unha ferramenta externa;
  - vídeo: necesita `ffmpeg`;
  - PDF: necesita `pdftoppm` ou MuPDF.
- **Ampliación:** un `Thumbnailer` que chame a un executable externo, activable na configuración se a imaxe o inclúe. A interface xa o permite.
- **Interface:** vista en grade opcional na carpeta (`?vista=grade`) e `<img loading="lazy">`, sen JS.

### 2. Previsualización — **si (1,5–2,5 d)**

- Imaxes, PDF, audio e vídeo: o navegador xa sabe mostralos. Abonda servilos `inline` con `http.ServeContent`, que soporta Range (necesario para avanzar nos vídeos), nunha páxina con `<img>`, `<embed>`/ligazón, `<audio>` ou `<video>`.
- Texto: no servidor, escapado nun `<pre>`, cun límite (p. ex. 1 MiB) e só se é UTF-8 válido sen NUL. Se non, «non se pode previsualizar» e descarga.
- **O risco principal é XSS gardado:** servir contido dos usuarios na mesma orixe ca a web.
  - Lista permitida de tipos `inline`. HTML, SVG, XML e calquera outro tipo descárganse sempre (`attachment`).
  - En toda resposta de contido: `X-Content-Type-Options: nosniff` e `Content-Security-Policy: sandbox; default-src 'none'; img-src 'self'; media-src 'self'`. Co `sandbox`, mesmo un SVG aberto directamente non executa scripts nin usa a sesión.
  - Mellora futura: servir o contido bruto desde unha orixe separada, con URL asinadas de curta duración.
- O mesmo rexistro `Previewer` permite engadir máis adiante Markdown renderizado (goldmark + sanitizador) ou CSV coma táboa.

### 3. Editor de texto plano — **si, con control de conflitos (2–3 d)**

- **`<textarea>` e formulario POST sen JS**, coma o resto das webs. Editores avanzados (CodeMirror…) quedan para despois como mellora progresiva.
- **Que se pode editar:** lista de extensións (`.txt .md .csv .json .yaml .yml .toml .ini .conf .log .xml .html .css .js .sh`…) + UTF-8 válido + sen NUL + ≤ 1 MiB. Só con permiso `write`.
- **Conflitos (o máis importante):** mentres alguén edita na web, outro equipo pode cambiar o mesmo ficheiro por Syncthing.
  - O formulario leva o SHA-256 da versión cargada. Ao gardar, se o ficheiro cambiou no disco, non se sobrescribe: mostra o conflito e ofrece gardar coma `nome (copia web AAAA-MM-DD HHMM).ext`.
  - Sobrescribir pasa pola papeleira e pola escritura atómica.
- **Fidelidade ao ficheiro:** os navegadores envían o `<textarea>` con saltos CRLF (especificación HTML). Antes de gardar hai que restaurar o estilo orixinal (LF ou CRLF), o BOM e o salto final; se non, cada edición cambiaría todo o ficheiro en todos os equipos.
- Crear un ficheiro de texto novo reutiliza o mesmo editor.

### 4. Ligazóns públicas con caducidade — **si; é a principal función de SFTPGo que se perdía (3–4 d)**

- **Modelo `shares`:** `id`, `token_hash` (SHA-256; o token, de 128 bits aleatorios en base64url, só se mostra unha vez ao crealo), `resource_id`, `path`, `kind` (`file`/`dir`), `created_by`, `created_at`, `expires_at` (**obrigatoria**), `password_hash` (opcional), `max_downloads` (opcional), `downloads`, `last_access`, `revoked_at`. Sen `allow_upload` de momento; queda como ampliación con outra migración.
- **Ao crear:** caducidade por defecto 7 días e máximo configurable polo admin en `settings` (p. ex. 30 días). Hai que ter `write` no recurso (ou un permiso futuro `share`, previsto no enum de `grants`).
- **En cada acceso** compróbase:
  - que a ligazón non caducou nin se revogou, nin chegou ao máximo de descargas;
  - que **quen a creou segue activo e con acceso ao recurso** (sacalo do grupo mata as súas ligazóns);
  - que a ruta segue existindo dentro da raíz (`os.Root`).
- **Ruta `/p/<token>`.**
  - Ficheiro: páxina con nome, tamaño e Descargar (e previsualización, se existe).
  - Carpeta: listaxe de só lectura e descarga en `.zip` en streaming (`archive/zip`, sen temporais).
- **Seguridade:** é a primeira superficie anónima.
  - Límite de intentos por IP no contrasinal e nos tokens descoñecidos.
  - `X-Robots-Tag: noindex`.
  - `Referrer-Policy: same-origin`, non `no-referrer`, que rompe a comprobación de `Origin` (ver CLAUDE.md).
  - As mesmas cabeceiras de contido ca a previsualización.
  - Token descoñecido → 404 xenérico.
- **Xestión:**
  - cada usuario ve e revoga as súas ligazóns na web;
  - o admin ve todas no panel;
  - limpeza periódica das caducadas.
- O zip de carpetas grandes pode cargar un servidor pequeno: limitar o tamaño total (configurable) e unha descarga simultánea por ligazón.

## Pasos

Cada paso remata con algo verificable e mantén `make demo` funcionando.

### 1. `internal/store` e importación de `state.json` (1–2 d) — **feito (2026-12-02)**
- BD `<estado>/syncply.db`, migracións e `schema_version`. `pairing.Store` sobre SQLite; importación única de `state.json`.
- **Verificar:** probas de migración desde BD baleira e desde `state.json` real; `make demo`.
- **Feito:**
  - `internal/store`: SQLite en modo WAL, unha conexión, ficheiros con 0600 (tamén `-wal`/`-shm`); migracións consecutivas e transaccionais; rexeita unha BD cun esquema máis novo.
  - `pairing.StateStore` (`SQLStore`; `JSONStore` só para importar). O servizo segue co estado en memoria e `Save` reescribe as táboas nunha transacción, con `context.WithoutCancel`.
  - `pairsrv -db` (por defecto `syncply.db` no directorio de `-state`, así que compose non cambia).
  - Verificado no contorno de desenvolvemento co `state.json` real: importáronse 2 usuarios, 2 equipos e 3 carpetas, os equipos seguen no Syncthing do servidor tras reconciliar, e un segredo novo mantense tras reiniciar.
  - **Pendente:** `make demo` completo (borra `.dev`).

### 2. `internal/accounts` (2–3 d) — **feito (2026-12-02)**
- Modelo, argon2id, verificación de bcrypt (`$2a$`/`$2y$`) e argon2id PHC de SFTPGo, límite de intentos, `Directory`/`PasswordChecker`/`AdminBackend`, eventos → `RequestReconcile`.
- **Verificar:** as probas actuais do panel e da web pasan coa nova implementación.
- **Feito:**
  - Migración 0002: `users`, `admins`, `groups`, `group_members`, `resources` (`home`/`shared`, `syncthing_id` estable), `grants` (`read`/`write`; *triggers* borran os permisos dun usuario ou grupo borrado). Datas en ms.
  - Contrasinais: argon2id (19 MiB, t=2, p=1) en PHC; verifica bcrypt e argon2id de SFTPGo (ata 256 MiB) e rehashéaos ao entrar; como moito 2 cálculos simultáneos; un usuario inexistente custa o mesmo tempo.
  - O límite de intentos xa o fai a web (`locked`/`failed`); non se duplica.
  - Grupos novos: recurso `<groupsDir>/<nome>` con ID `syncply-<aleatorio>`. O directorio créao o Syncthing do servidor. Borrar un usuario borra o seu recurso persoal (só a entrada, non os ficheiros).
  - Administradores: `EnsureAdmin` (primeiro arranque, só se non hai ningún) e `SetAdminPassword`. A sesión non caduca pola API (a web pécha por inactividade).
  - `OnChange` para avisar a pairing (o panel xa pedía a reconciliación; servirá ao importador e á web de ficheiros).
  - Proba de integración (`internal/accounts/web_test.go`): panel → web do usuario → vinculación → Syncthing (falso), con altas, cambios de grupo, contrasinal, borrados e erros mostrados no panel.
  - Dependencia nova: `golang.org/x/crypto` v0.59.0.
  - **Aínda sen conectar en `cmd/pairsrv`** (vai co importador do paso 3). Para os pasos 3/6: quitar o campo do segundo factor de SFTPGo dos formularios de login e o prefixo «SFTPGo:» das mensaxes do panel.

### 3. Importador desde SFTPGo (2–3 d) — **feito (2026-12-02)**
- Na primeira arrancada da versión nova, se `pairsrv.json` ten `sftpgo` e a BD non ten contas: importar usuarios (hash, estado, caducidade; os que non podían entrar no WebClient pasan a `web_allowed=false`), administradores, grupos, cartafoles, asignacións e persoais.
- **Só se importan coma `write` os recursos que hoxe se ofrecen.** O resto (permisos parciais, non locais, cifrados) vai a un **informe de importación** no rexistro e no panel, para que o admin decida.
- Hai que verificar o formato real de `users.password` e `admins.password` na 2.7.6. Os hashes doutros formatos (pbkdf2, crypt) quedan marcados para restablecer.
- **Verificar:** importar `dev/sftpgo-demo.json` carga os mesmos recursos que o `Snapshot` actual e cos mesmos IDs; entrar co contrasinal antigo funciona e rehashéao.
- **Feito:**
  - `sftpgo.Directory.Export` → `accounts.Import` (unha transacción; marca `sftpgo_import` na táboa `settings`, migración 0003, co informe). Só nunha BD sen contas e unha vez. Se SFTPGo aínda non ten usuarios nin grupos, non marca e volve mirar no seguinte arranque.
  - Regras: os recursos e a resolución de conflitos son os mesmos ca `Snapshot` (gaña a primeira ruta por orde de usuario). Un cartafol de grupo concédese ao grupo só se se ofrecía a **todos** os membros; se non, a cada usuario que o tiña (nunca máis acceso). Grupo sen membros: decide o propio grupo. Non se importan o grupo `syncthing`, os grupos de tipo pertenza nin os administradores desactivados, con rol ou sen `*`.
  - Verificado en 2.7.6: contrasinais `$2a$10$` (bcrypt) tanto en `users` coma en `admins`.
  - Proba `TestExportImportSameSnapshot`: a instantánea de SFTPGo e a de Syncply despois de importar son **idénticas** (IDs e rutas) nun contorno con casos difíciles (permiso de membro máis restritivo, `%username%`, grupo sen membros, cartafol dun usuario, só lectura, non local, desactivados, caducados, sen web).
  - `pairsrv` usa `accounts` (Directory, contrasinais, panel). `PAIRSRV_ADMIN_USER`/`PAIRSRV_ADMIN_PASSWORD` crean o primeiro administrador se non hai ningún (despois de importar). `admin.homesDir` acéptase pero xa non se usa.
  - Panel: **Desactivar/Activar** usuario (o equipo perde e recupera o acceso sen volver vincular).
  - `make demo`/`make fresh`: preparan SFTPGo e **despois** arrancan pairsrv, así cada demo é unha proba de actualización desde v0.5.x. A demo desactiva a bob desde o panel de Syncply (antes en SFTPGo).
  - Verificado: o contorno de desenvolvemento existente (v0.5.x + paso 1) importa 2 usuarios, 2 grupos, 3 recursos e o admin, e Syncthing queda igual (mesmas carpetas, rutas e equipos); bob e o admin entran cos contrasinais de SFTPGo; `make demo` pasa completo.
  - **Non publicar ningunha versión entre este paso e o 7:** desde aquí os contrasinais cambiados no panel xa non chegan ao WebClient de SFTPGo, e «Os meus ficheiros» segue apuntando a el ata o paso 5/6.
  - Pendente: mostrar o informe no panel (hoxe só no rexistro; queda gardado en `settings`).

### 4. `internal/webcore` (1 d) — **feito (2026-12-02)**
- Extraer sesións, CSRF, render e cabeceiras de `internal/pairing/web.go` e `admin.go`.
- **Verificar:** probas actuais sen cambios de comportamento.
- **Feito:**
  - `webcore.Guard` (CSP, nosniff, sen marcos, no-store, `Referrer-Policy: same-origin`, POST só da mesma orixe), `Sessions[T]` (cookie HttpOnly/SameSite=Strict/Secure, caducidade por inactividade, `Valid` opcional, flash), `Throttle`, `DevMode`, `RandToken`.
  - `Templates`: deseño común (`head`, `foot`, iconas `ico_*`) en `internal/webcore/templates/base.html` e función `date`. O pé ten un bloque opcional `pe_extra`: a atribución de SFTPGo vive en `internal/pairing/templates/pe.html` e marchará co paso 7 sen tocar `webcore`.
  - A web dos usuarios e o panel usan `webcore` (desaparecen as dúas copias de sesións e bloqueos). As probas de `pairing`, `accounts` e `pairsrv` pasan sen cambios; probas propias de `webcore`.
  - O cliente (`internal/client`) segue coa súa web; pódese pasar a `webcore` máis adiante se compensa.

### 5. `internal/files` + web de ficheiros básica (4–6 d) — **feito (2026-12-02)**
- Listar, descargar (Range), subir (multipart en streaming a temporal, sen límite de memoria), crear carpeta, renomear, mover, papeleira, descargar carpeta en zip, filtro de ficheiros internos e `scan` despois de escribir.
- **Verificar:** probas de `os.Root` (`..`, ligazóns simbólicas cara a fóra), subida de 1 GB cun servidor con pouca memoria, o ficheiro subido chega a un cliente da demo en ~2 s, e un borrado vai á papeleira.
- **Feito:**
  - `internal/files`: todo por `os.Root` (Go 1.27: `Link`, `Rename`, `MkdirAll`, `RemoveAll`). Rutas validadas por compoñente; os nomes internos de Syncthing nin se ven nin se aceptan; nomes novos sen `/ \ < > : " | ? *` nin punto ou espazo final (Windows). Subida a `.syncthing.web-<aleatorio>.tmp` + `Link` ao nome final (nunca sobrescribe; «nome (2).ext»). Mover/renomear non sobrescriben (comprobación antes do `rename`: pode haber unha carreira mínima). Zip en streaming.
  - **Papeleira dentro do recurso** (`.stversions/papeleira/<AAAAMMDD-HHMMSS>-<aleatorio>/<ruta orixinal>`), non fóra coma dicía o plan: mesmo sistema de ficheiros, todo dentro de `os.Root`, e Syncthing non sincroniza `.stversions` (verificado). Purga diaria (`files.trashDays`, 30 por defecto). Pendente: restaurar desde a web.
  - Escaneo de Syncthing (`stapi.Scan`, `POST /rest/db/scan?folder=&sub=`) despois de cada cambio, sen esperar.
  - `internal/webfiles` en `/ficheiros/` coa sesión da web dos usuarios (`pairing.Web.EnableFiles`/`Sessions`): índice de recursos (marca «só lectura»), carpetas con ruta, descarga (sempre `attachment` + `application/octet-stream`; a vista previa será o paso 8), zip, subir varios ficheiros, nova carpeta, renomear, mover (ruta de destino escrita), levar á papeleira. Os recursos `read` vense sen accións. Prazos de 2 h nas transferencias (`ResponseController`), límite por subida `files.maxUploadMB` (4096). A ligazón «Os meus ficheiros» e a navegación da páxina principal levan a `/ficheiros/` (xa non ao WebClient de SFTPGo).
  - `pairsrv` monta o disco dos recursos (`/srv/sftpgo/data`) en `compose.yaml` e `deploy/compose.yaml`. **O stack do hosting tamén o ten que montar.**
  - Verificado: probas de seguridade (`..` codificado, ligazóns cara a fóra tamén intermedias, recursos doutro usuario, outra orixe, só lectura, límite de tamaño, conta desactivada); no contorno: subido pola web chega aos dous clientes en 1,4–2 s (antes ~13 s), a papeleira borra nos clientes en 1,4 s e non chega a eles; capturas en Chromium (ordenador e móbil); a CSP bloquea `fetch`. `make demo` ten un paso novo (subida pola web → 3 clientes, 2 s).
  - Sen verificar: subida de 1 GB cun servidor con pouca memoria (o código non garda o corpo en memoria: `MultipartReader` + `io.Copy`).

### 6. Web de usuario unificada e dominios (1–2 d) — **feito (2026-12-02)**
- Inicio con «Os meus ficheiros», «Vincular un equipo» e «Os meus equipos».
- `nube.*` → pairsrv. `web.filesURL` deixa de usarse; pola migración, aceptala e ignorala.
- **Feito:**
  - Rutas: `/` (entrada; con sesión → `/ficheiros/`, ou `/vincular` se a web de ficheiros está desactivada), `/vincular` (descarga, texto e código; a única con recarga automática), `/equipos` (recursos, equipos, revogar; volve aquí tras revogar). Barra común con pestanas (`barra_usuario` en `internal/webcore/templates/base.html`), a mesma en `/ficheiros/`.
  - Sen o campo do segundo factor de SFTPGo nos dous formularios de entrada; textos sen SFTPGo. O pé di agora que Syncply importa as contas de SFTPGo (atribución ata o paso 7).
  - `/web/…` (ligazóns gardadas do WebClient) → `/`. As ligazóns compartidas de SFTPGo deixan de funcionar.
  - `deploy/Caddyfile`: os dous dominios → pairsrv; SFTPGo xa non se publica. `web.filesURL`/`SYNCPLY_FILES_URL` só se usan se a web de ficheiros está desactivada (quitada de `deploy/compose.yaml`).
  - Instalación nova: `PAIRSRV_ADMIN_USER`/`PASSWORD` (en compose, os `SFTPGO_ADMIN_*` de `.env`) crean o primeiro administrador. `pairsrv admin-password [-db] NOME` (+ `make admin-password U=…` en `deploy/`) crea ou cambia administradores (a WebAdmin xa non se publica).
  - `stproto` le o código en `/vincular`. Verificado: probas, `make demo`, capturas en Chromium (`/vincular`, `/equipos`, móbil), entrada → `/ficheiros/`, `/web/client/files` → `/ficheiros/`, `deploy/compose.yaml` válido. **Sen verificar:** a pila de `deploy/` enteira con Caddy (faise no paso 7, coa actualización desde v0.5.x).

### 7. Migración do despregamento (2 d) — **feito (2026-12-03)**
- **v0.6.0:** compose con pairsrv servindo `nube.*`. SFTPGo segue no compose **parado e sen dominio** para poder volver atrás (a súa BD non se toca). Nas notas da versión: o que se cambie despois perderíase ao volver atrás.
- Stack do hosting (`hosting-podman`): mesmos cambios (outro repositorio).
- **v0.7.0 (feito, publicado e aplicado no servidor o 2026-12-03):** fóra o importador (`internal/sftpgo` enteiro, `accounts/import.go`, `JSONStore`/`ImportJSONState`, `HookHandler` e `-hook-listen`, `pairing.SFTPGoVersion` e `pe.html`, `web.filesURL`/`SYNCPLY_FILES_URL`, `stproto sftpgo-setup`). Queda a comprobación dos hashes bcrypt/argon2id (os importados só se reescriben ao entrar). Os IDs `sftpgo-*` de Syncthing consérvanse (cambialos obrigaría a vincular de novo).
  - **Rutas:** os datos móntanse en `/srv/syncply/data` (antes `/srv/sftpgo/data`); migración 0004 da BD (rutas dos recursos; borra `settings.sftpgo_import`) e `accounts.MovedDataPath` para `admin.groupsDir` de `pairsrv.json`. pairsrv non arranca se hai recursos en `/srv/syncply/data` e non existe (compose sen actualizar) nin se atopa un `state.json` sen `syncply.db` (v0.5.x: hai que pasar pola v0.6.1). O Syncthing do servidor arranca un intre coas rutas vellas inexistentes (sen `.stfolder` non borra nada) ata que pairsrv as cambia.
  - **`deploy/`:** sen o servizo `sftpgo` nin o volume `sftpgo-lib`; `-db` no canto de `-state`; `.env` con `NUBE_DOMAIN`, `ADMIN_USER`, `ADMIN_PASSWORD` e sen `PAIRSRV_HOOK_TOKEN`: `make up` migra con `migrar-env.sh`. Volver á v0.6.1: só restaurando `pairsrv-state` (rexeita o esquema v4).
  - **Desenvolvemento:** sen SFTPGo; `stproto seed` crea no panel os grupos `comun` (alice e bob) e `privado` (alice) de `dev/demo.json`; a demo busca os IDs pola etiqueta; `make -s folderid L=comun` para os scripts (`podman-compose run` remata as liñas con `\r`).
  - **Hosting:** `setup.sh` renomea `DOMAIN_SFTPGO` → `DOMAIN_NUBE` e `SFTPGO_ADMIN_PASSWORD` → `ADMIN_PASSWORD`, rexeita < v0.7.0; sen volume `sftpgo`; `ACTUALIZAR-v0.7.0.md`.
  - **Verificado:** `make test`, `make demo`, `make installtest`, `make updatetest` e `make deploytest` (agora desde v0.6.1: contas creadas no panel, cliente v0.6.1 por HTTPS → `.env` migrado, rutas en BD e Syncthing, sincroniza nos dous sentidos sen perder ficheiros; e instalación nova); `setup.sh` do hosting nunha copia; `check-stack`. **Sen verificar:** `make wintest`/`winupdatetest` (só cambian o ID e a ruta do recurso de proba).
- **Verificar:** `make` cunha instalación v0.5.x real (volumes de SFTPGo e pairsrv) → v0.6.0: os clientes seguen vinculados e sincronizando sen tocar nada, e os usuarios entran co contrasinal de sempre.
- **Feito (2026-12-02):**
  - `deploy/compose.yaml`: SFTPGo no perfil `sftpgo` (non arranca, sen portos nin `depends_on`). `make up` párao antes de arrancar e bórrao despois: con podman-compose os contedores da v0.5.x dependen del (`--requires`) e non se pode borrar ata que `up` os recrea; e parado non abonda (podman trata `unless-stopped` coma `always` e arrancaríao ao reiniciar o equipo). `make setup-sftpgo` só avisa.
  - `init.sh`: sen sección `sftpgo` nin `web.filesURL` (unha instalación nova quedaba agardando 2 min pola BD de SFTPGo e saía). As que veñen de v0.5.x conservan o seu `pairsrv.json`.
  - `deploy/README.md`: actualizar desde v0.5.x e **volver atrás** (hai que recuperar `state.json.migrado` e apartar `syncply.db*`; se non, a v0.5.x arrancaría sen equipos).
  - Quitado o paquete de Linux no formato anterior (`update.PackageFiles`, `make dist`, `Containerfile.pairsrv`); `make updatetest` parte agora dun cliente co código de v0.5.0.
  - **`make deploytest`** (`dev/deploytest.sh`): `deploy/` de v0.5.0 coa imaxe de ghcr, SFTPGo cos usuarios de proba e un cliente v0.5.0 (Debian con systemd) vinculado por HTTPS coa CA interna de Caddy (dominios `*.internal`: curl resolve `*.localhost` sempre a 127.0.0.1) → `deploy/` actual e `make up` → comprobacións (SFTPGo borrado, importación, HTTPS nos dous dominios, contrasinais de alice, bob e admin, `/ficheiros/` e subida que chega ao cliente v0.5.0, «Os meus equipos» no cliente, sincronización nos dous sentidos) → volta á v0.5.0 cos pasos do README e actualización outra vez → instalación nova (sen SFTPGo, administrador de `.env`). Sen portos publicados (o equipo xa ten un Syncthing no 22000). `stproto` acepta `PAIRSRV_URL` e le o código tamén en `/` (v0.5.x).
  - Stack do hosting (`hosting-podman`): sen `sftpgo` nin `setup` (podman-compose 1.3 bórraos co `--remove-orphans` do `down` previo á recreación), pairsrv cos datos e os dous dominios, `setup.sh` rexeita versións < v0.6.0; instrucións en `stacks/syncply/ACTUALIZAR-v0.6.0.md`.
  - Publicadas v0.6.0 e v0.6.1 (imaxes públicas en ghcr sen tocar nada) e aplicadas no servidor real (2026-12-03).

### 8. Funcionalidades avaliadas (8,5–12,5 d, en calquera orde) — **feito (2026-12-05), sen publicar**
Previsualización → editor → miniaturas → ligazóns públicas. Cada unha cos seus «Verificar» en Chromium/Puppeteer, coma a web do cliente.
- **Feito:**
  - **Páxina de cada ficheiro** (`?ver=1`; o nome na listaxe leva a ela, a descarga é unha icona á parte; a URL sen parámetros segue sendo a descarga). Rexistro de tipos en `internal/files/view` (extensión → `Kind`, MIME inline, editable).
  - **Previsualización:** imaxe, son, vídeo, PDF (nun `<iframe>` + «abrir nunha lapela») e texto (`<pre>` no servidor, ≤ 1 MiB, UTF-8 sen controis). Contido en `?bruto=1` só para os tipos da lista, con `CSP: sandbox` (o PDF sen sandbox, que o visor de Chromium non o admite, pero con `frame-ancestors 'self'`); HTML, SVG e XML vense escapados no `<pre>` e nunca inline.
  - **Editor** (`?editar=1`, `accion=gardar`): `<textarea>` sen JS, hash SHA-256 da versión cargada; se cambiou, non sobrescribe (409) e ofrece «Gardar como copia» (`nome (copia web AAAA-MM-DD HHMM).ext`). `files.Replace`: temporal + ligazón dura da versión anterior á papeleira + `rename` (o nome nunca desaparece). `view.Restyle` restaura CRLF/LF, BOM e salto final. «Novo ficheiro de texto» na carpeta (`accion=texto`, sen extensión → `.txt`).
  - **Miniaturas** (`internal/thumbs`, `golang.org/x/image`): JPEG (orientación EXIF propia), PNG, GIF, WebP, BMP; 256 px, rexeita > 50 Mpx con `DecodeConfig`, 2 á vez, unha xeración por clave, caché en `<dir da BD>/miniaturas` (en `deploy/`, o volume `pairsrv-state`) con purga LRU por tamaño (`files.thumbCacheMB`, 256; `files.noThumbnails`). As imaxes danadas gárdanse como marca baleira e sérvese un GIF transparente (vese a icona). Vista en grade `?vista=grade`/`lista`, lembrada nunha cookie.
  - **Ligazóns públicas** (migración **0005** `shares`, `internal/shares`, web en `internal/webfiles/shares.go`): «Compartir» na páxina de ficheiro e carpeta (días, contrasinal e máximo de descargas opcionais); o enderezo só se mostra ao crear. `/p/<token>`: ficheiro (descarga e previsualización se non hai máximo de descargas) ou carpeta (listaxe, descarga de cada ficheiro, zip con límite e un á vez por ligazón). Cada acceso comproba caducidade, revogación, descargas e que quen a creou siga activo con escritura no recurso. Límites por IP (último de `X-Forwarded-For`) e por ligazón; `X-Robots-Tag: noindex`. `/ficheiros/ligazons` (as do usuario, revogar) e `/admin/ligazons` (todas, revogar, caducidade máxima e tamaño do zip en `settings.shares`). Purga diaria das caducadas/revogadas hai > 30 días. `admin_head` pasou a `webcore`; `pairing.Web.AdminPage` engade seccións ao panel.
  - **Verificado:** `make test` (probas novas en `files`, `view`, `thumbs`, `shares`, `webfiles`: CSP, só lectura, ligazóns cara a fóra, conflitos, `..` nas ligazóns, contrasinais, bloqueos, panel); en Chromium (Puppeteer) sobre o `.dev` existente (migración 0005 aplicada a unha BD con datos): previsualizacións (PDF no marco, son con duración), editor que garda con CRLF, grade (claro, escuro, móbil), fluxo completo de ligazóns (crear, anónimo, contrasinal, descarga, revogar desde o panel → 404).
  - **Verificado despois:** `/security-review` sen achados; detrás de Caddy en `make deploytest` (ligazón `https://` co dominio da web de ficheiros, descargada sen sesión); no servidor da cooperativa coa v0.8.0 («todo parece funcionar», o usuario, 2026-12-05).
  - **Sen verificar:** ~~vídeo real no navegador~~ (comprobado polo usuario, 2026-12-07); que o ficheiro editado chegue a un cliente (no contorno usado ningún cliente sincroniza `comun`; o cambio é un `rename` + escaneo coma as subidas); o límite de intentos por IP con `X-Forwarded-For` real.

### 9. (Opcional) WebDAV (1–2 d)
Só se alguén o pide: montar unidades sen o cliente.

## Riscos

- **Seguridade:** agora somos responsables do servidor de ficheiros, do almacenamento de contrasinais e das ligazóns anónimas. Antes da v0.6.0, revisión de seguridade (`/security-review`) dos pasos 2, 5 e das ligazóns.
- **Funcións que se perden:** SFTP/FTP, OIDC/LDAP, cotas, auditoría e o *defender*. Recuperables polas interfaces previstas se fan falta.
- **Retrocesos de versión:** só son seguros entre v0.6.0 e v0.5.x mentres a BD de SFTPGo siga intacta.
