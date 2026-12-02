<p align="center"><img src="docs/logo.svg" alt="Syncply" width="200"></p>

# Syncply — nube de ficheiros lixeira para grupos de confianza (SFTPGo + Syncthing)

Syncply é unha nube de ficheiros propia para o teu grupo: as carpetas
compartidas viven nun servidor voso e aparecen en todos os vosos ordenadores
coma unha carpeta máis. Cando alguén garda ou modifica un documento, o cambio
chega só aos equipos de quen ten acceso a esa carpeta, sen enviar ficheiros
por correo nin preocuparse de cal é a última versión. Os cambios envíanse á
vez ao servidor e aos ordenadores dos compañeiros que estean conectados; se
estades na mesma oficina, pasan directamente dun equipo a outro, máis rápido
e reducindo o emprego de Internet. Tamén se pode entrar desde o
navegador para consultar ou subir ficheiros desde calquera sitio.

Por dentro, Syncply combina [SFTPGo](https://github.com/drakkan/sftpgo), un
servidor de ficheiros con acceso por SFTP e web que xestiona usuarios e
permisos, co núcleo de [Syncthing](https://syncthing.net/), que sincroniza as
carpetas cos equipos. Os usuarios instalan un cliente (`syncply`) que se
vincula co servidor e mantén os seus recursos sincronizados nunha carpeta
local.

**Para quen é.** Grupos pequenos de persoas que se coñecen e confían entre si
(colectivos, cooperativas, familias, equipos de traballo pequenos) e que queren
aloxar os seus propios ficheiros nun servidor seu, sen depender dun provedor
de nube nin manter unha plataforma pesada.

**Avantaxes.**

- **Os teus ficheiros, no teu servidor.** Ninguén alleo ao grupo garda nin
  le os vosos documentos, non pagades unha subscrición por persoa e non
  dependedes dunha gran empresa.
- **Traballas coma sempre.** Os ficheiros están nunha carpeta normal do teu
  ordenador e funcionan sen conexión; cando volves ter rede, os cambios
  envíanse sós.
- **Fácil de poñer en marcha.** Descargas o programa, pegas un texto e
  escribes un código que ves na web do servidor. Non hai que configurar nada
  máis.
- **Cada quen ve só o que lle toca.** Os permisos que xa tedes no servidor
  deciden que carpetas recibe cada persoa, e os cambios aplícanse axiña.
- **Todos os teus equipos, baixo control.** Podes usalo no portátil e no
  ordenador de casa, ver que equipos tes vinculados e retirar o acceso a un
  que perdiches ou xa non usas.
- **Rápido e económico.** Os equipos do grupo intercambian os ficheiros
  directamente entre eles, mesmo na mesma oficina, sen pasar sempre polo
  servidor: as copias chegan antes e o servidor pode ser pequeno e barato.

**Estado.** Prototipo funcional en desenvolvemento. O fluxo completo
(vincular, recibir recursos, sincronizar nos dous sentidos, revogar) está
verificado en contedores. O despregamento de produción
([deploy/](deploy/README.md)) está probado en local, aínda non nun servidor
real. Os instaladores de Linux e Windows están probados (Windows 11 nunha VM,
aínda sen asinar), e o de macOS está pendente. O plan a medio prazo
é que pairsrv substitúa SFTPGo ([PLAN-SEN-SFTPGO.md](PLAN-SEN-SFTPGO.md)).

**Limitacións.**

- Só recursos en **disco local** con **permiso de escritura completo** (non
  S3, nin cifrado de SFTPGo, nin SFTP remoto; tampouco recursos de só lectura).
- O que escribe Syncthing non pasa por SFTPGo: **non se aplican cotas, filtros
  de ficheiros nin hooks**.
- A **revogación non é instantánea** para os pares que non estean conectados
  ao servidor, e cada equipo ve os identificadores e nomes dos outros equipos
  cos que comparte recursos.
- O servidor non pode impoñer só lectura a un par, e un servidor comprometido
  podería introducir equipos alleos: o modelo presupón **confianza** no
  servidor e entre os membros do grupo.
- Pensado para **poucos usuarios e equipos**: todos conectan con todos.

Web para persoas usuarias: [lindae-coop.github.io/syncply](https://lindae-coop.github.io/syncply/) (fonte en [docs/](docs/index.html)).

Ver [CLAUDE.md](CLAUDE.md) para o contexto e as decisións do proxecto.

**Servidor en produción:** ver [deploy/README.md](deploy/README.md)
(Caddy + Syncthing + pairsrv; desde v0.6.0 sen SFTPGo).

## Contorno de desenvolvemento

Só fai falta **Podman** (rootless), **podman-compose** e **make**. Nin Go nin
Syncthing se instalan no equipo: todo corre en contedores.

```sh
make demo     # parte de cero e valida o fluxo completo
make fresh    # parte de cero con SFTPGo preparado e sen emparellar
# (as dúas preparan SFTPGo antes de arrancar pairsrv, que importa os seus
# usuarios: cada demo é tamén unha proba de actualización desde v0.5.x)
make ui C=3   # abre a web do cliente 3 no navegador (como o acceso directo)
make web          # abre a web de pairsrv (código de vinculación e descarga)
make otp U=alice  # código de vinculación actual dun usuario de proba
make blob U=alice # texto de vinculación dun usuario de proba
make dist         # paquete de Linux co instalador
make dist-windows # instalador de Windows (syncply.exe autoinstalable)
make installtest  # proba o paquete nun Debian con systemd
make deploytest   # proba deploy/ (HTTPS) e a actualización do servidor desde v0.5.0
make winvm-install WIN_ISO=... # instala Windows 11 na VM de probas (unha vez)
make wintest      # proba o instalador de Windows na VM
make status   # estado de dispositivos, carpetas e conexións
make help     # resto de ordes
make clean    # para os contedores e borra o estado (./.dev)
```

Que levanta `compose.yaml`:

| Servizo      | Papel                                                    |
|--------------|----------------------------------------------------------|
| `sftpgo`     | SFTPGo 2.7.6 (BD SQLite), datos en `/srv/sftpgo/data`    |
| `st-server`  | Syncthing do servidor; ve os datos de SFTPGo na mesma ruta |
| `st-client1` | Cliente de proba (alice): `syncply daemon` + o seu Syncthing; web en `127.0.0.1:8411` |
| `st-client2` | Cliente de proba (bob); web en `127.0.0.1:8412`          |
| `st-client3` | Cliente de proba (alice, segundo equipo); web en `127.0.0.1:8413` |
| `pairsrv`    | Servizo de emparellamento (`cmd/pairsrv`); web dos usuarios en `127.0.0.1:8090` |
| `tools`      | Go 1.27 para executar `cmd/stproto` e os tests           |

- A API REST de Syncthing só é accesible desde a rede interna `stnet` e con
  API key (`ST_APIKEY`, cun valor por defecto só para desenvolvemento). O
  único porto publicado é a web dos clientes `syncply`, e só en `127.0.0.1`.
- O estado de cada nodo garda en `./.dev/<nodo>` (ignorado por git). Os
  datos sincronizados están en `./.dev/<nodo>/data/`.
- `PUID=0`: en Podman rootless o root do contedor é o teu usuario, así que os
  ficheiros de `./.dev` son teus. (Con Docker sería root de verdade.)

## pairsrv

Emparella equipos co Syncthing do servidor mediante un **código de
vinculación** que o usuario ve na **web de pairsrv**, e mantén a configuración do servidor de acordo co rexistro
`usuario → equipos` e cos permisos de SFTPGo. Reconcilia:

- en cada emparellamento e revogación;
- cando **SFTPGo avisa** dun cambio en usuarios ou grupos: unha regra do
  xestor de eventos (`pairsrv-sync`) chama a `POST /internal/v1/sync` nun
  listener separado (`-hook-listen`, `:8081`) cun token compartido
  (`PAIRSRV_HOOK_TOKEN`). Aplícase en ~1 s;
- periodicamente (`-reconcile`; 5 min en desenvolvemento, para que a demo
  probe os avisos). Cobre os cambios que non xeran eventos en SFTPGo
  (cartafoles), un Syncthing reiniciado ou avisos perdidos.

Le **directamente a BD de SFTPGo** (só lectura) — ver
[internal/sftpgo](internal/sftpgo/directory.go):

- **Usuarios:** activos, sen caducar e non borrados. Se un usuario se
  desactiva, os seus equipos saen do servidor e os seus tokens deixan de
  valer; ao reactivalo, volven sen emparellar de novo.
- **Recursos:** o directorio persoal e os cartafoles virtuais (propios e dos
  grupos, aplicados como fai SFTPGo) en **disco local** e con **permiso de
  escritura completo**: `*`, ou `list`, `download`, `upload`, `overwrite`,
  `create_dirs`, borrar e renomear. Esíxese na raíz do recurso e en calquera
  ruta con permisos propios dentro del, porque Syncthing escribe sen pasar
  por SFTPGo.
- IDs en Syncthing: `sftpgo-home-<usuario>` e `sftpgo-folder-<cartafol>`.
- Configuración: [dev/pairsrv.json](dev/pairsrv.json).

### HTTPS e modo de desenvolvemento

pairsrv escoita en HTTP e vai **detrás dun proxy inverso con HTTPS** (que
conserve a cabeceira `Host`). Os clientes validan o certificado coas CA do
sistema, como un navegador: as renovacións do proxy non lles afectan. (Cun
certificado dunha CA propia, hai que instalala nos equipos.)

`web.publicURL` é a URL do proxy e ten que ser `https://`: pairsrv non
arranca con `http://`, e o cliente rexeita textos de vinculación con
`http://`. A única excepción é o **modo de desenvolvemento**, `SYNCPLY_DEV=1`
(en `compose.yaml` para todos os contedores; en `make installtest`, como
drop-in do servizo): permite `http` e as cookies van sen `Secure`.

### Web dos usuarios e código de vinculación

Na raíz de pairsrv (`/`; en desenvolvemento `make web`,
`http://127.0.0.1:8090`) o usuario entra co **usuario e contrasinal de
SFTPGo**, que se comproban coa API de SFTPGo (`GET /api/v2/user/token`;
`sftpgo.apiURL`). Se ten activado o segundo factor en SFTPGo, indica tamén
ese código. Dentro ve:

- o **código de vinculación**: 6 díxitos que cambian cada 30 s, cunha barra
  co tempo restante (a páxina recárgase soa; sen JavaScript). É un TOTP
  cun segredo por usuario xerado e gardado por pairsrv (no seu estado), non
  o 2FA de SFTPGo: non fai falta ningunha app autenticadora. Se o código
  actual xa se usou, mostra o seguinte, que xa se acepta;
- as **descargas** do cliente (`web.downloads`; pairsrv serve os ficheiros
  dun directorio en `/descargas/` con `-downloads`; en desenvolvemento,
  `./dist`; en produción, os que leva a propia imaxe de pairsrv). O cliente é **xenérico**: o mesmo binario para todos os
  servidores;
- o **texto de vinculación** (`syncply1:` + base64url dun JSON
  `{"v":1,"url","user","server"}`), cun botón **Copiar** (único script da
  web, `/static/copy.js`; sen el cópiase a man). Indica ao cliente a URL de
  pairsrv (`web.publicURL`, obrigatoria), o usuario e o Device ID do
  Syncthing do servidor (o cliente rexeita o emparellamento se pairsrv
  responde con outro). **Non leva segredos**: sen o código non serve para
  vincular;
- os recursos que se lle ofrecen e os seus equipos (cantos de cantos), cun
  botón **Revogar…** en cada un: leva a unha páxina de confirmación (sen a
  recarga automática da principal) e o equipo deixa de sincronizar ao
  momento. Desde a web non se pide o código de vinculación, porque o
  usuario xa entrou co seu contrasinal de SFTPGo; desde o cliente doutro
  equipo segue facendo falta;
- unha ligazón **Os meus ficheiros** (na barra e en «Recursos») ao WebClient
  de SFTPGo, para ver, descargar e subir ficheiros desde o navegador.
  URL en `web.filesURL` (p. ex. `https://ficheiros.example.org/web/client`;
  `init.sh` xérraa co dominio de SFTPGo) ou, se falta, na variable
  `SYNCPLY_FILES_URL` (`deploy/compose.yaml` constrúea con `SFTPGO_DOMAIN`, así
  que as instalacións anteriores teñen a ligazón sen tocar nada). Sen
  ningunha das dúas non se mostra. En desenvolvemento o WebClient está en
  `http://127.0.0.1:8091/web/client`.

Sesión en memoria (15 min sen actividade) con cookie `HttpOnly`,
`SameSite=Strict` e `Secure` (agás en desenvolvemento); POST só da mesma orixe; `Cache-Control: no-store`; 5 contrasinais
incorrectos seguidos bloquean o usuario 5 min nesta web.

| Método e ruta                | Autenticación | Uso                                   |
|------------------------------|---------------|---------------------------------------|
| `POST /api/v1/pair`          | usuario + código | `{user, otp, deviceID, deviceName}` → `{serverDeviceID, serverAddresses, token, syncthingOptions}` |
| `GET /api/v1/devices`        | Bearer token  | equipos do usuario (conectado, última conexión, cal é o actual) |
| `DELETE /api/v1/devices/{id}`| Bearer token + `{otp}` | revoga un equipo do usuario    |

- Un código non se pode reutilizar; 5 fallos seguidos bloquean o usuario 5 min.
- Límite de equipos por usuario (`maxDevicesPerUser`).
- Un equipo vinculado a un usuario non pode vinculalo outro.
- O estado garda en `./.dev/pairsrv/syncply.db` (SQLite con migracións en
  `internal/store/migrations`; só o hash dos tokens). Un `state.json` de
  versións anteriores impórtase ao arrancar e queda coma `state.json.migrado`.

### Panel de administración (`/admin/`)

Para xestionar usuarios e recursos sen entrar en SFTPGo (en
desenvolvemento `http://127.0.0.1:8090/admin/`; na web dos usuarios hai unha
ligazón ao pé). Entra un **administrador de SFTPGo** coas súas credenciais
(e o seu 2FA se o ten). Cada operación faise coa **API REST de SFTPGo co
token dese administrador** (`internal/sftpgo/panel.go`), non escribindo na
BD, así que valen os seus permisos e as validacións de SFTPGo; os cambios
chegan a Syncthing co aviso do xestor de eventos (~1 s).

- **Usuarios:** listaxe con estado, grupos, recursos que sincroniza e número
  de equipos; crear, cambiar o contrasinal, cambiar os grupos e borrar
  (escribindo o nome para confirmar). Os creados no panel **non teñen
  carpeta persoal**: directorio persoal `<admin.homesDir>/<usuario>` con
  só `list` e `download` en `/` (pairsrv non o ofrece), grupo primario
  `syncthing` e os grupos escollidos como secundarios. O panel só cambia os
  grupos **secundarios**; os primarios e os de pertenza vense pero
  cámbianse en SFTPGo.
- **Grupos:** cada grupo creado no panel leva **un único recurso**: un
  cartafol virtual co mesmo nome en `<admin.groupsDir>/<grupo>`, montado en
  `/<grupo>` con todos os permisos (así os membros recíbeno en Syncthing).
  Só se poden borrar desde o panel os grupos con ese formato e sen membros;
  bórranse o grupo e o cartafol en SFTPGo, os ficheiros quedan no disco.
- Ao **borrar un usuario** desde o panel, pairsrv esquece tamén os seus
  equipos e o segredo do código; ao crear un usuario, igual (por se houbo
  antes outro co mesmo nome borrado directamente en SFTPGo, que si deixa o
  rexistro en pairsrv).
- Nomes: letras e números ASCII, `.`, `_` e `-` (ata 64; van en rutas do
  disco). Contrasinais de polo menos 8 caracteres (e as regras de SFTPGo).
- Seguridade: cookie propia (`Path=/admin/`) coas mesmas protección ca a web
  dos usuarios; a sesión remata cando caduca o token de SFTPGo (20 min) ou
  tras 15 min sen uso; 5 contrasinais incorrectos bloquean ese
  administrador 5 min no panel. As restricións de IP dos administradores de
  SFTPGo aplícanse á IP de pairsrv.
- Configuración opcional en `pairsrv.json`:
  `"admin": {"disabled": false, "homesDir": "/srv/sftpgo/data/usuarios", "groupsDir": "/srv/sftpgo/data/grupos"}`
  (estes son os valores por defecto; as rutas teñen que estar no disco que
  comparten SFTPGo e o Syncthing do servidor). Syncthing crea o directorio
  do recurso se aínda non existe; SFTPGo, cando entra un usuario.

## Ficheiros de Syncthing en SFTPGo

Un grupo **primario** `syncthing` oculta en SFTPGo (`deny_policy` 1) os
ficheiros internos de Syncthing: `.stfolder`, `.stversions`, `.stignore`,
`~syncthing~*` e `.syncthing.*.tmp`. Así os usuarios non os ven nin os poden
borrar (borrar `.stfolder` para a sincronización da carpeta). Os conflitos
(`*.sync-conflict-*`) si se ven: son contido do usuario. Os patróns de `/`
só se herdan dun grupo primario; ao integrar en SFTPGo isto debería ir no
código.

## Datos de proba

[dev/sftpgo-demo.json](dev/sftpgo-demo.json) (contrasinais
públicos, só para desenvolvemento). `make proto ARGS=sftpgo-setup` créaos en
SFTPGo e crea a regra de eventos. Todos teñen o grupo primario `syncthing`:

| Usuario | Directorio persoal | `/comun` (grupo `equipo`) | `/arquivo` (grupo) |
|---------|--------------------|---------------------------|--------------------|
| alice   | escritura → **sincroniza** | escritura → **sincroniza** | só lectura → non |
| bob     | só lectura → non   | escritura → **sincroniza** | só lectura → non   |

## Cliente `syncply`

Un só binario ([cmd/syncply](cmd/syncply/main.go), [internal/client](internal/client)):

- `syncply daemon`: servizo de usuario. **Arranca e vixía o seu propio
  Syncthing** (proceso fillo con `--no-restart`: reinícioo ao momento se
  Syncthing pide reiniciarse e con espera crecente se falla) e serve a web
  de configuración só en `127.0.0.1` (porto libre).
  - Syncthing vai en `<dir>/syncthing` (`0700`), coa **API nun socket Unix**
    (`gui.sock`; en Windows, porto libre en loopback) e unha API key
    aleatoria gardada no estado. Busca o binario `syncthing` xunto a `syncply`
    ou no PATH (`-syncthing`). Con `-st-url` usa un Syncthing externo.
    - Cada vez que Syncthing arranca aplica os **valores seguros por
    defecto** compilados (`client.DefaultSyncthingOptions`: sen
    descubrimento global, relays, NAT, informes de uso nin de erros, nin
    autoactualización) e, por riba, as `syncthingOptions` que deu pairsrv
    ao vincular (`syncthingOptions` na súa configuración).
  - Nesa web o usuario:
  - vincula o equipo en dous pasos: pega o **texto de vinculación** (valídase
    e compróbase que o servidor responde), confirma «Vas vincular con
    <host> como <usuario>» e introduce o **código de vinculación**. Se o
    código falla, volve á confirmación sen pegar de novo o texto. A URL de
    pairsrv, o usuario e o Device ID do servidor gárdanse no estado
    (`state.json`);
  - se o servidor cambia de enderezo, **actualiza a conexión** desde "Os
    meus equipos" pegando o texto novo e o código (só do mesmo servidor e
    usuario): cambia a URL e o token, sen tocar recursos, carpetas nin a
    pausa;
  - ve os recursos que sincroniza (estado, tamaño) e os que ofrece o
    servidor, escolle a carpeta local de cada un e acepta, ou deixa de
    sincronizar (os ficheiros locais quedan);
  - escolle a carpeta cun **explorador de carpetas** propio (icona de
    carpeta; o navegador non dá rutas completas): navega, crea se quere
    unha «Nova carpeta» e preme «Sincronizar aquí» (ou «Mover aquí»). Se a
    carpeta non está baleira, pide confirmar que se compartirá o seu
    contido;
  - **cambia a carpeta local** dun recurso xa aceptado: os ficheiros
    **móvense** (pausa a carpeta en Syncthing, renomea, cambia `path`,
    retoma), non se descargan de novo. Só a unha carpeta nova ou baleira e
    na mesma unidade; noutra unidade explícase como facelo (deixar de
    sincronizar e volver aceptar). Non se cambia só a ruta: con outra
    carpeta baleira, Syncthing tomaría os ficheiros como borrados e
    enviaría os borrados aos outros equipos;
  - pausa 1 h / 8 h (retómase só), ou **detén** (para o proceso de
    Syncthing; lémbrase entre reinicios) e arranca;
  - ve os seus equipos e revoga outros (cun código de vinculación novo);
  - as páxinas **actualízanse soas**: o daemon segue os eventos do seu
    Syncthing (`/rest/events`) e avisa por SSE (`GET /events`); a páxina
    volve pedir o seu HTML e substitúe as rexións que cambiaron, agás a que
    o usuario está usando (foco, despregable aberto, campo editado), que se
    pon ao día ao saír dela. A lista de equipos (de pairsrv) recárgase
    tamén cada 60 s. Sen JavaScript, ligazón «Actualizar».
- `syncply open`: o que executa o **acceso directo**. Le `ui.json` (porto e
  clave de control, `0600`, só do usuario), pídelle ao daemon unha URL de
  acceso dun só uso (60 s) e ábrea no navegador. O usuario non ten que saber
  porto, enderezo nin contrasinal.
- `syncply shortcut`: crea o acceso directo `syncply` no menú de aplicacións (Linux,
  `~/.local/share/applications/syncply.desktop`). En Windows faino `syncply
  install` (ver [Instalador de Windows](#instalador-de-windows)).

Seguridade da web: só loopback; URL de acceso dun só uso → cookie de sesión
`HttpOnly`, `SameSite=Strict`; comprobación de `Host` (DNS rebinding) e de
`Origin`/`Sec-Fetch-Site` nos POST (CSRF); CSP só con scripts propios
(`script-src 'self'`, `/static/live.js`).

O cliente non ten configuración de servidor: todo vén do texto de
vinculación e da resposta de pairsrv. (As instalacións anteriores con
`syncply.json` aparecen sen vincular; volver vincular co mesmo usuario renova o
token do equipo.)

No contorno, os contedores `st-clientN` usan a imaxe
[dev/Containerfile.client](dev/Containerfile.client) (Go + binario de
Syncthing 2.1.7). A API de Syncthing vai en TCP interno (`-st-gui
0.0.0.0:8384`, `ST_APIKEY`) para que `stproto` siga chegando a ela.
En desenvolvemento, `web.publicURL` de pairsrv é `http://pairsrv:8080` (a
URL coa que chegan os contedores), aínda que a web se abra en
`127.0.0.1:8090`.

Probar a web en desenvolvemento: `make fresh`, `make web` (entrar como
`alice` co contrasinal de [dev/sftpgo-demo.json](dev/sftpgo-demo.json)),
`make ui C=1` e vincular co texto e o código que mostra a web de pairsrv.
`make blob U=alice` e `make otp U=alice` dan o mesmo texto e código sen
abrir o navegador (entran na web co contrasinal de proba).

## Instalador de Linux

`make dist` xera `dist/syncply-linux-amd64.tar.gz`, que leva **un só
ficheiro**: `syncply`, **autoinstalable**, co `syncthing` 2.1.7 da imaxe
oficial fixada e as [licenzas](packaging/linux/LICENZAS.txt) dentro
(comprimidos con `go:embed`, etiqueta `embedsyncthing`, coma en Windows). O tar
só serve para conservar o permiso de execución ao descargalo. De momento só
amd64. **Non leva configuración de ningún servidor**: o mesmo paquete vale
para todos.

`syncply` sen argumentos (dobre clic ou `./syncply` no terminal) = `syncply
install`; o instalado, sen argumentos, abre a configuración. Instala **só para
o usuario, sen root** ([install_linux.go](cmd/syncply/install_linux.go)), coas
mesmas rutas que o `install.sh` de ata v0.4.1 (instalar por riba actualiza):

- binarios en `~/.local/share/syncply/bin` (`syncply`, `syncthing`,
  `LICENZAS.txt` e `.syncthing.sha256`, a marca do Syncthing embebido
  instalado), estado en `~/.config/syncply` (`0700`; borra o `syncply.json` das
  versións anteriores, que xa non se usa);
- `syncply daemon` como **servizo de systemd de usuario** (`syncply.service`); sen
  systemd de usuario, arranque automático XDG (`~/.config/autostart`) e
  arráncao xa (rexistro en `~/.config/syncply/syncply.log`);
- acceso directo `syncply` no menú;
- antes de substituír os binarios pecha o daemon en marcha (systemd, pidfile
  ou canle de control);
- **progreso**: no terminal e, se hai sesión gráfica (`DISPLAY`/`WAYLAND_DISPLAY`),
  nunha páxina local que abre no navegador antes de empezar
  ([install_progress_linux.go](cmd/syncply/install_progress_linux.go)):
  `127.0.0.1`, porto libre, URL cun token aleatorio, comprobación de `Host`,
  CSP sen scripts, recarga cada segundo (`meta refresh`). Ao rematar redirixe á
  web local cunha URL de acceso dun só uso («Vincular este equipo») ou mostra o
  erro; despois o instalador pecha (como moito 2 min). Sen terminal nin
  navegador, avisa con `notify-send`. `-no-open`: sen navegador;
- `syncply uninstall` desinstala e conserva a configuración (identidade do
  equipo) e as carpetas sincronizadas.

O daemon instalado, ao arrancar, instala o Syncthing que leva dentro se non
coincide coa marca: así as actualizacións só teñen que substituír `syncply`.

`make installtest` ([dev/installtest.sh](dev/installtest.sh)) próbao nun
Debian 13 con systemd e un usuario normal, na rede do contorno: o paquete leva
só `syncply`, instalar con `./syncply` (cun `xdg-open` falso que fai de
navegador: progreso e redirección á web local), servizo activo, vincular como alice desde a web (texto de vinculación,
confirmación e código), recibir ficheiros de
`/comun`, reiniciar o equipo, revogar o equipo e desinstalar. Require o
contorno en marcha con SFTPGo preparado (`make demo` ou `make fresh`).

## Instalador de Windows

`make dist-windows` xera `dist/syncply-windows-amd64.exe`: un só ficheiro,
**autoinstalable**, co `syncthing.exe` 2.1.7 oficial dentro (comprimido con
`go:embed`, etiqueta `embedsyncthing`) e as licenzas. O zip de Syncthing
descárgase das publicacións de GitHub e verifícase co SHA-256 fixado no
[Makefile](Makefile) (o publicado en `sha256sum.txt.asc`; a sinatura GPG non
se comproba). Compílase con `-H windowsgui` (sen xanela de consola); desde
unha consola, `syncply` engánchase a ela para mostrar a saída.

Dobre clic no `.exe` descargado = `syncply install`. **Só para o usuario, sen
administrador** ([install_windows.go](cmd/syncply/install_windows.go)):

- binarios en `%LOCALAPPDATA%\Programs\syncply`, estado en `%LOCALAPPDATA%\syncply`
  (non en `Roaming`: a identidade do equipo non debe viaxar co perfil),
  rexistro do daemon e de Syncthing en `%LOCALAPPDATA%\syncply\syncply.log`;
- arranque ao iniciar sesión con `HKCU\…\Run`; acceso directo `syncply` no menú
  Inicio (`syncply open`, creado con PowerShell/`WScript.Shell`); entrada en
  «Aplicacións instaladas» (`HKCU\…\Uninstall\syncply`) que executa `syncply
  uninstall`;
- arranca o daemon e abre a web para vincular. Se xa había un daemon,
  pídelle que se peche (`POST /_control/shutdown` coa clave de `ui.json`) e
  agarda antes de substituír os binarios: serve tamén para actualizar;
- o daemon é **único por estado** (mutex con nome); `Syncthing` arráncase sen
  xanela (`CREATE_NO_WINDOW`), coa API en loopback (porto libre + API key);
- o acceso directo volve arrancar o daemon se non está en marcha; os erros
  sen consola móstranse nunha caixa de diálogo;
- `syncply uninstall` (pregunta; `-quiet` non) quita todo isto e conserva o
  estado e as carpetas. O `syncply.exe` en execución bórrao un `cmd` ao rematar.

Ao rematar Syncthing (pechar o daemon, desinstalar, actualizar), syncply mata
se fai falta **toda a árbore** de procesos: Syncthing 2.x lanza un proceso
fillo e en Windows matar o pai deixábao orfo, sincronizando e bloqueando
`syncthing.exe`. En Windows vai nun *Job Object* con `KILL_ON_JOB_CLOSE` (se o
daemon morre, Syncthing tamén); en Linux, nun grupo de procesos.

### Probas en Windows (`make wintest`)

Probado nunha VM con Windows 11 Enterprise (avaliación, 26H2, es-ES) como
usuaria **sen administrador**. A VM ([dev/winvm/](dev/winvm/)) é QEMU/KVM
dentro dun contedor Podman conectado á rede do contorno (chega a `pairsrv` e
`st-server` polos seus nomes); o disco queda en `.winvm/` (~20 GB).

```sh
make winvm-install WIN_ISO=/ruta/Win11_Enterprise_Eval.iso   # unha vez, 30-40 min, desatendida
make fresh && make dist-windows && make wintest                # ~5 min
```

- `winvm-install`: instalación desatendida ([autounattend.xml](dev/winvm/autounattend.xml):
  sen TPM nin arranque seguro, usuarios `admin` e `ana`, contrasinal
  `syncply`, `ana` entra soa) e un axente PowerShell ([agent.ps1](dev/winvm/agent.ps1))
  que executa na sesión de `ana` as ordes de [winvm.py](dev/winvm/winvm.py).
- `wintest` ([dev/wintest.sh](dev/wintest.sh)) parte sempre dunha copia nova
  do Windows instalado: descargar de pairsrv, instalar, vincular como alice
  (texto + código), recibir e enviar ficheiros, reiniciar Windows, revogar,
  matar o daemon (sen Syncthing orfo; `syncply open` volve arrancalo) e
  desinstalar. `KEEP=1` deixa a VM acesa ao rematar.
- Durante a proba: VNC en `127.0.0.1:5900`; capturas e teclado/rato con
  `podman exec syncply-winvm python3 /winvm/winvm.py shot /work/x.png | key alt-tab | click X Y`.

Visto a man co dobre clic (ficheiro marcado como descargado de Internet):

- **SmartScreen** bloquea o `.exe` sen asinar («Windows protegió su PC»,
  «Editor desconocido»); hai que premer «Más información» → «Ejecutar de todas
  formas».
- Ao arrancar Syncthing, o **Firewall de Windows** pregunta por «Syncthing -
  Open Source Continuous File Synchronization» (non por Syncply). «Permitir»
  pide o contrasinal dun administrador; se se cancela, as conexións saíntes
  (servidor, relay) funcionan, pero non as entrantes nin o descubrimento local.
- Logo a mensaxe «Syncply instalado» e, ao aceptala, Edge coa páxina
  «Vincular este equipo». (Antes a mensaxe quedaba agochada detrás do
  navegador ou do aviso do Firewall; agora vai primeiro e `MB_TOPMOST`.)
- Reinstalar nun equipo revogado: a web mostra a conta e os recursos de antes
  con «Sen conexión co servidor», sen dicir que foi revogado.

Pendente: asinar o `.exe`; icona e metadatos (recurso `.syso`); arm64;
decidir que facer co aviso do Firewall; avisar na web dun equipo revogado.

## Actualizacións do cliente

Os clientes **actualízanse sós desde o servidor ao que están vinculados**
([internal/update](internal/update/update.go),
[cmd/syncply/update.go](cmd/syncply/update.go)):

- Cada versión publicada (`vX.Y.Z`) leva en `/descargas/`, xunto aos paquetes,
  un **manifesto asinado** (`update.json`: versión, ficheiro, SHA-256 e tamaño
  de cada plataforma; `update.json.sig`: Ed25519). A **clave é do proxecto,
  non do operador**: a privada só está no segredo `SYNCPLY_UPDATE_KEY` da CI
  e as públicas van compiladas no cliente
  ([keys.go](internal/update/keys.go)). Un servidor comprometido non pode
  instalar binarios propios: só reter actualizacións. O cliente **nunca baixa
  de versión** e as compilacións de desenvolvemento non se actualizan.
- O daemon comproba o manifesto 2 min despois de arrancar e cada 6 h (±20 %;
  `-update-every`, `-no-update`). Se hai unha versión maior: descarga o
  paquete, comproba tamaño e SHA-256, executa `syncply version` do novo e
  instala:
  - **Linux**: substitúe `syncply` no directorio de instalación (gardando
    `syncply.old` e `syncthing.old`), pecha Syncthing limpamente e
    **reexecútase** (mesmo PID: systemd non o ve caer); o `syncply` novo instala
    ao arrancar o Syncthing que leva dentro. Só se `syncthing` está xunto a
    `syncply` e o directorio é escribible (o que fai o instalador).
    **Clave do manifesto `linux-amd64-v2`** (paquete dun só ficheiro). Os
    clientes ata v0.4.1 buscan `linux-amd64` e esixen
    `syncply-linux-amd64/{syncply,syncthing}`: **v0.5.0 publica tamén ese
    formato** (`syncply-linux-amd64-anterior.tar.gz`, non se mostra na web)
    para que se actualicen; as versións seguintes xa non (quitalo de
    `update.PackageFiles`, do [Makefile](Makefile) e do
    [Containerfile](deploy/Containerfile.pairsrv)). Un cliente ≤ v0.4.1 que
    non se actualice mentres v0.5.0 é a última quedará sen actualizacións e
    haberá que reinstalalo a man (decisión: só hai dous usuarios).
  - **Windows**: executa o `syncply.exe` novo como `install -update`: o mesmo
    camiño ca unha instalación a man por riba (pecha o daemon pola canle de
    control, substitúe os binarios, actualiza «Aplicacións instaladas» e
    arranca o daemon novo). Sen diálogos; os erros van a `syncply.log` e, se
    falla, volve arrancar o daemon instalado. O ficheiro descargado non leva
    marca de Internet, así que SmartScreen non intervén.
- `syncply update` (ou «Buscar actualizacións agora» en «Os meus equipos»)
  comproba agora; a web local mostra a versión, a última comprobación e os
  erros.
- `make update-key` xerou a clave (`.keys/`, fóra de git). Para cambiala:
  engadir a pública nova a `keys.go`, publicar polo menos unha versión
  asinada coa vella e despois retirala. `relsign` ([cmd/relsign](cmd/relsign/main.go))
  xera claves e asina; a imaxe asina se recibe o segredo `update_key`
  (`podman build --secret id=update_key,src=.keys/syncply-update.key …`);
  sen el (compilación local), sae sen manifesto e os clientes dese servidor
  non se actualizan.
- Probas: `make updatetest` (Linux, Debian con systemd) e `make winupdatetest`
  (VM de Windows): instalan v0.0.1, vinculan, publican v0.0.2 asinada cunha
  clave de desenvolvemento (`.dev/update-dev.key`, aceptada só con
  `SYNCPLY_DEV=1` e `SYNCPLY_UPDATE_PUBKEY`) e comproban que o cliente se
  actualiza, segue vinculado e sincronizando, e rexeita un manifesto
  manipulado. En Linux, v0.0.1 compílase desde a etiqueta v0.4.1 e instálase
  co seu `install.sh`; despois v0.0.2 chega polo paquete no formato anterior e
  v0.0.3 polo paquete dun só ficheiro (mesmo PID en todo o camiño).
- **Migración desde v0.1.0**: os clientes v0.1.0 non teñen actualizador; hai
  que reinstalalos unha vez a man (descarga da web do servidor por riba da
  instalación: consérvanse vinculación e carpetas). Desde aí, sós.

## Pasos solos

```sh
make up
make proto ARGS="init"
make proto ARGS="sftpgo-setup"               # o mesmo que `pairsrv setup-sftpgo` + datos de proba
make proto ARGS="pair st-client1 alice"      # le o código na web de pairsrv
make proto ARGS="pending st-client1"
make proto ARGS="accept st-client1 sftpgo-folder-comun"
make proto ARGS="devices st-client1"
make proto ARGS="revoke st-client1 st-client3 alice"
```

## Licenza

Copyright (C) 2026 Lindæ S. Coop. Galega.

Syncply é software libre: podes redistribuílo e modificalo nos termos da
[GNU Affero General Public License](LICENSE), versión 3 ou (á túa elección)
calquera versión posterior (SPDX: `AGPL-3.0-or-later`). Distribúese **sen
ningunha garantía**; ver o texto completo en [LICENSE](LICENSE).

- **Servizo en rede (AGPL, sección 13):** se modificas pairsrv ou o cliente e
  ofreces o servizo a outras persoas, tes que ofrecerlles o código fonte da túa
  versión. As webs de pairsrv e do cliente ligan ao código no pé
  (`internal/webcore/templates/base.html`, `internal/client/templates/base.html`):
  se tes cambios propios, apunta esa ligazón ao teu repositorio.
- **Binarios:** `packaging/licenzas.sh` xera ao compilar o `LICENZAS.txt` de
  cada paquete (cabeceira de `packaging/linux/` ou `packaging/pairsrv/`, as
  licenzas do código de terceiros que enlaza segundo `go list -deps` e o texto
  da AGPL). Os paquetes do cliente instálano xunto a `syncply`; a imaxe de
  pairsrv lévao en `/usr/share/licenses/syncply/`.
- **Syncthing** (embebido nos paquetes do cliente e no servidor) é MPL-2.0 e
  **SFTPGo**, AGPL-3.0: ambos son compatibles con esta licenza.
- **Termos adicionais de SFTPGo** ([NOTICE](https://github.com/drakkan/sftpgo/blob/main/NOTICE),
  AGPL §7): quen ofrece SFTPGo pola rede configurándoo desde unha interface
  propia (pairsrv crea usuarios e grupos desde `/admin/` e comproba
  contrasinais coa súa API) ten que (1) atribuír claramente o proxecto SFTPGo,
  (2) non dar a entender que SFTPGo o avala nin que hai relación co proxecto e
  (3) ofrecer a todas as persoas usuarias unha ligazón ao código fonte da
  versión de SFTPGo usada no seu repositorio. O pé das webs de pairsrv faino
  coa versión `pairing.SFTPGoVersion` (`internal/pairing/web.go`): se
  despregas outra versión de SFTPGo ou unha modificada, cambia esa constante ou
  a ligazón.
- **Interface de SFTPGo:** o tema do WebAdmin e do WebClient (KeenThemes:
  HTML, CSS, JS e iconas `ki-*`) **non é software libre**. Só se pode usar
  dentro do produto SFTPGo, e as interfaces de SFTPGo baseadas nel non se
  poden usar en obras derivadas sen permiso explícito do equipo de SFTPGo (ver
  a sección «License» do seu README). Por iso as webs de Syncply non copian
  nada del: usan `internal/brand`.
