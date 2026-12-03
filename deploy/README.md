# Servidor Syncply en produción

Syncthing + pairsrv en contedores, detrás de **Caddy** (HTTPS
automático con Let's Encrypt). Funciona con `podman-compose` ou con
`docker compose` (`make … COMPOSE="docker compose"`).

| Servizo   | Exposto                       | Para que                                            |
|-----------|-------------------------------|-----------------------------------------------------|
| caddy     | 80, 443/tcp                   | `https://DOMINIO_SYNCPLY` e `https://DOMINIO_NUBE` → pairsrv |
| syncthing | 22000/tcp e 22000/udp         | conexións dos clientes (`tcp://` e `quic://DOMINIO_SYNCPLY:22000`) |
| discosrv  | 8443/tcp                      | descubrimento global propio (P2P)                   |
| relaysrv  | 22067/tcp                     | relay propio, só con token (P2P)                    |
| pairsrv   | —                             | só a través de Caddy: web dos usuarios e ficheiros, panel, descargas e API dos clientes |

A API de Syncthing está só nun **socket Unix** dentro do seu volume, con API
key. Syncthing e pairsrv usan o UID/GID 1000.

## Requisitos

- Un servidor Linux con `podman` + `podman-compose` (ou Docker).
- Dous nomes DNS apuntando a el (p. ex. `syncply.example.org` para a
  vinculación e `nube.example.org` para a nube) **antes de arrancar**: Caddy
  pide os certificados ao arrancar. Os dous serven a mesma web de pairsrv
  (ata v0.5.x o segundo era o de SFTPGo: os usuarios seguen entrando no
  enderezo de sempre).
- Portos abertos no cortalumes: 80/tcp, 443/tcp, 22000/tcp, 22000/udp,
  8443/tcp, 22067/tcp.
- Con **Podman rootless**:
  - portos baixos: `sudo sysctl net.ipv4.ip_unprivileged_port_start=80`
    (e gardalo en `/etc/sysctl.d/`);
  - que os contedores sigan ao pechar a sesión e arranquen co equipo:
    `loginctl enable-linger $USER` e
    `systemctl --user enable --now podman-restart.service`.

## Instalación

```sh
git clone https://github.com/lindae-coop/syncply.git syncply && cd syncply/deploy
./init.sh syncply.example.org nube.example.org   # crea .env e pairsrv.json
make up                       # compila pairsrv cos paquetes do cliente e arranca todo
```

Despois, entrar no panel (`https://syncply.example.org/admin/`) co
administrador de `.env` e crear grupos e usuarios.

A imaxe de pairsrv leva dentro os paquetes do cliente (Linux e Windows,
compilados en [Containerfile.pairsrv](Containerfile.pairsrv)): os usuarios
descárganos do propio servidor, en `https://DOMINIO_SYNCPLY/descargas/`.

Tamén hai unha imaxe xa compilada para cada versión,
`ghcr.io/lindae-coop/syncply-pairsrv:<versión>` (CI en
[.github/workflows/release.yml](../.github/workflows/release.yml)); úsaa o
stack do hosting da cooperativa. Esa imaxe leva tamén o **manifesto asinado
das actualizacións** (`/descargas/update.json`): ao actualizar o servidor a
unha versión nova, os clientes vinculados actualízanse sós en menos de 6 h.
Unha imaxe compilada aquí (`make up`) non o leva (fai falta a clave do
proxecto): os clientes seguen funcionando pero non se actualizan sós.

`init.sh` xera segredos aleatorios en `.env` (permisos 600), entre eles o
contrasinal do primeiro administrador do panel. Non sobrescribe ficheiros que
xa existan.

## Dar de alta usuarios

No **panel de administración**, `https://DOMINIO/admin/` (calquera dos dous
dominios). O primeiro administrador é o de `.env` (`ADMIN_USER` e
`ADMIN_PASSWORD`): créase ao arrancar se aínda non hai ningún.

O panel crea usuarios, grupos cun recurso compartido cada un (en
`/srv/syncply/data/grupos/<grupo>`), decide quen está en cada grupo e
desactiva usuarios. Desactívase con `"admin": {"disabled": true}` en
`pairsrv.json`.

O usuario entra co seu usuario e contrasinal en `https://DOMINIO`: alí ten
os seus ficheiros, a descarga do cliente, o texto e o código de vinculación,
e os seus equipos.

## Contrasinais e segredos (`.env`)

| Variable                | Uso                                                       |
|-------------------------|-----------------------------------------------------------|
| `SYNCPLY_DOMAIN`, `NUBE_DOMAIN` | os dous dominios (ver [Requisitos](#requisitos)) |
| `ADMIN_USER`, `ADMIN_PASSWORD` | administrador inicial do panel. Só se usan para **crealo** se aínda non hai ningún |
| `ST_APIKEY`             | API key do Syncthing do servidor (só a usa pairsrv)       |
| `RELAY_TOKEN`           | acceso ao relay (tamén está en `pairsrv.json`)            |

- **Garda `.env`** nun xestor de contrasinais ou xunto ás copias.
- **Cambiar o contrasinal dun administrador do panel (ou crear outro):**
  `make admin-password U=admin` (pide o contrasinal sen mostralo). Cambiar
  `ADMIN_PASSWORD` en `.env` non cambia o dun administrador que xa
  existe.
- **`ST_APIKEY`:** pódese cambiar en `.env` e `make up` (Syncthing e pairsrv
  len o novo valor ao arrancar).
- **`RELAY_TOKEN`:** cambialo obriga a todos os clientes a «Actualizar a
  conexión»: cámbiao en `.env` e en `pairsrv.json` e `make up`.

## Descubrimento e P2P

O propio servidor fai de **servidor de descubrimento** (`stdiscosrv`) e de
**relay** (`strelaysrv`). A infraestrutura pública de Syncthing só se usa
como apoio, se se activa (ver [Apoio público](#apoio-público-syncthing-foundation)).

- Os clientes anuncian os seus enderezos no noso descubrimento e buscan alí
  os dos pares (os pares introducidos teñen enderezo `dynamic`). Conectan
  directamente se poden (tamén coa axuda de UPnP/NAT-PMP); se non, a través
  do noso relay.
- Cada servizo xera o seu certificado no primeiro arranque. pairsrv le os
  certificados (volumes `discosrv` e `relaysrv`), calcula os Device ID e
  envía aos clientes as URL fixadas (`?id=…`), xunto co **token do relay**
  (`RELAY_TOKEN` en `.env`; sen el o relay rexeita a conexión e non se une
  ao pool público).
- O servidor Syncthing non os usa: os clientes conéctanse a el polo seu
  enderezo fixo.
- Configuración: `p2p` en `pairsrv.json`. Sen esa sección, sistema pechado:
  P2P só na mesma LAN (descubrimento local) e, entre redes, a través do
  servidor.

O descubrimento é aberto (calquera pode anunciarse nel, como o público), pero
só dá os enderezos de quen coñeza o Device ID.

Os clientes reciben estas opcións **ao vincular**: un cambio posterior chega
aos equipos xa vinculados cando o usuario fai «Actualizar a conexión» (ou
volve vincular). Se se perde o volume `discosrv` ou `relaysrv`, cambia o seu
Device ID e pasa o mesmo.

### Apoio público (Syncthing Foundation)

Se o servidor cae, os clientes en redes distintas deixan de atoparse: o
descubrimento e o relay propios están nel. Para iso, en `p2p` de
`pairsrv.json`:

- **`publicDiscovery`** (`true` por defecto en `init.sh`): os clientes
  anúncianse e buscan tamén nos servidores públicos de descubrimento
  (`"default"` en `globalAnnounceServers`, despois do noso). Estes servidores
  ven os Device ID e as IP dos equipos, non os ficheiros.
- **`publicRelays`** (`false` por defecto): engade a reserva pública de relays
  (`dynamic+https://relays.syncthing.net/endpoint`) ao noso. O tráfico vai
  cifrado de extremo a extremo, pero cada relay é unha escoita á parte coa
  mesma prioridade: **un par pode usar un relay público aínda que o noso
  funcione**, e os públicos teñen límites de velocidade.

Sen os dous, sistema só con servidores propios. Como calquera cambio en
`p2p`, chega aos equipos xa vinculados con «Actualizar a conexión».

Verificado en local (2.1.7) cos nosos descubrimento e relay inaccesibles:
dous clientes sen descubrimento local nin conexión directa atopáronse no
descubrimento público e conectaron por un relay público.

## Copias de seguridade

| Volume          | Contido                                                  |
|-----------------|----------------------------------------------------------|
| `data`          | ficheiros dos usuarios (e a papeleira da web, en `.stversions/papeleira` de cada recurso) |
| `syncthing`     | **identidade do servidor** (certificado = Device ID) e índices |
| `pairsrv-state` | `syncply.db` (SQLite): contas, grupos, recursos, equipos vinculados, tokens e segredos dos códigos |
| `discosrv`, `relaysrv` | certificados (Device ID fixados nos clientes)     |

`syncply.db` usa o modo WAL: cópiaa co servizo parado (`podman-compose stop
pairsrv`) ou con `sqlite3 syncply.db ".backup copia.db"`, xunto cos ficheiros
`syncply.db-wal` e `-shm` se se copia en quente sen `.backup`.

Se se perde o volume `syncthing`, o servidor ten outro Device ID e os
clientes rexéitano: todos terían que volver vincular. Garda tamén `.env` e
`pairsrv.json`.

## Datos dos usuarios nun directorio do equipo

Por defecto os ficheiros van no volume `data`. Para telos nun directorio do
equipo (máis doado de copiar ou de poñer noutro disco), cambia en
`compose.yaml`, nos servizos `syncthing` e `pairsrv`, a liña
`- data:/srv/syncply/data` por:

```yaml
      - /srv/syncply-datos:/srv/syncply/data:z
```

O directorio ten que pertencer ao UID/GID 1000 **dentro dos contedores**:

```sh
sudo mkdir -p /srv/syncply-datos
sudo chown 1000:1000 /srv/syncply-datos                # Docker ou Podman con root
podman unshare chown 1000:1000 /srv/syncply-datos      # Podman rootless (directorio do teu usuario)
```

A ruta de dentro (`/srv/syncply/data`) non se cambia: é a que gardan Syncthing
e as contas. Para mover datos existentes, para os servizos (`make down`),
copia o contido do volume (`podman volume mount` ou un contedor temporal) e
arranca de novo.

## Actualizar

```sh
git pull && cd deploy && make up
```

Cada versión migra o que fai falta ao arrancar (`.env` en `make up`, a BD
en pairsrv). As notas de cada versión din o que cambia.

### Desde v0.6.x (v0.7.0)

O mesmo `git pull && make up`:

- `make up` migra `.env` (`migrar-env.sh`): `SFTPGO_DOMAIN` → `NUBE_DOMAIN`,
  `SFTPGO_ADMIN_USER`/`SFTPGO_ADMIN_PASSWORD` → `ADMIN_USER`/`ADMIN_PASSWORD`,
  e sae `PAIRSRV_HOOK_TOKEN`. As seccións `sftpgo` e `web.filesURL` de
  `pairsrv.json` ignóranse (pódense borrar).
- O volume `data` móntase agora en `/srv/syncply/data` (antes
  `/srv/sftpgo/data`): pairsrv migra as rutas dos recursos ao arrancar e o
  Syncthing do servidor segue cos mesmos ficheiros. Se se montaba un
  directorio do equipo (ver [Datos dos usuarios nun directorio do
  equipo](#datos-dos-usuarios-nun-directorio-do-equipo)), cambiar a ruta de
  dentro nos dous servizos; se non, pairsrv non arranca e dío no rexistro.
- O volume `sftpgo-lib` (a BD de SFTPGo de antes da v0.6.0) xa non se usa:
  cando todo vaia ben, `podman volume rm syncply-server_sftpgo-lib`.
- **Antes de actualizar, copia** o volume `pairsrv-state` e `.env` (ver
  [Copias de seguridade](#copias-de-seguridade)). A v0.6.1 non arranca coa BD
  xa migrada («esquema v4 máis novo»): para volver a ela, `make down`,
  restaurar esa copia de `pairsrv-state` e `.env`, `git checkout v0.6.1` e
  `make up`. Pérdese o que se cambiase despois nas contas e os equipos
  vinculados despois de actualizar.

### Desde v0.5.x

Hai que pasar antes pola **v0.6.1**, que importa as contas de SFTPGo:
`git checkout v0.6.1 && make up`, comprobar que todo vai ben (ver o
README desa versión) e despois actualizar a esta. A v0.7.0 non arranca se
atopa o estado da v0.5.x sen migrar.

## Estado e logs

```sh
make ps                                  # contedores e portos
make logs                                # todos os servizos
podman-compose logs -f pairsrv           # un servizo: caddy, syncthing, discosrv, relaysrv, pairsrv
```

Ao arrancar, pairsrv escribe as URL de descubrimento e relay que envía aos
clientes (`P2P: …`).

## Problemas habituais

- **Caddy non obtén o certificado** (`logs caddy`): os dous dominios teñen
  que apuntar a este equipo e os portos 80 e 443 teñen que ser accesibles
  desde internet. En Podman rootless, comprobar
  `net.ipv4.ip_unprivileged_port_start`. Moitos intentos fallidos esgotan
  o límite de Let's Encrypt durante unha hora.
- **pairsrv non arranca** (`logs pairsrv`): `web.publicURL` ten que ser
  `https://`; agarda a Syncthing e aos certificados de discosrv e relaysrv
  ata 2 minutos e despois sae (reinicia só).
- **A web non acepta o usuario:** o usuario ten que estar activo no panel.
  Despois de varios intentos fallidos, a entrada bloquéase uns minutos.
- **O usuario non ve recursos:** no panel, ten que estar nun grupo (os
  usuarios creados no panel non teñen recurso persoal). Os cambios
  aplícanse aos equipos en ~1 s.
- **O cliente vincula pero non sincroniza:** o porto 22000 (tcp e udp) ten
  que ser accesible desde fóra (`nc -vz DOMINIO_SYNCPLY 22000` desde outra
  rede); `serverAddresses` de `pairsrv.json` ten que levar o dominio público.
- **Os clientes non conectan entre eles fóra da LAN:** portos 8443 e 22067
  accesibles; os equipos vinculados antes de activar ou cambiar `p2p`
  necesitan «Actualizar a conexión».
- **Os ficheiros tardan:** Syncthing agarda uns 10 s a agrupar cambios; o
  normal son 10–20 s.

## Desinstalar

```sh
make down                     # para e borra os contedores; os volumes (datos) quedan
podman-compose down -v        # ⚠ borra tamén TODOS os volumes: ficheiros, BD, identidades
```

Nos equipos dos usuarios: en Linux, `syncply uninstall` (en
`~/.local/share/syncply/bin`); en Windows, desde «Aplicacións instaladas». Os dous conservan as carpetas sincronizadas e a
configuración. Convén revogar antes o equipo desde «Os meus equipos».

## Probado

Esta pila verifícase en local con `make deploytest` (desde a raíz do
repositorio; dominios `*.internal` coa CA interna de Caddy): unha
instalación v0.6.1 (imaxe de ghcr) con contas creadas no panel e un cliente
vinculado por HTTPS (sen `SYNCPLY_DEV`) actualízase co `deploy/` actual e
`make up` (migración de `.env` e das rutas, contrasinais, HTTPS nos dous
dominios, web de ficheiros, panel e o cliente sincronizando sen tocar nada),
e unha instalación nova arranca co administrador de `.env`. P2P: dous
clientes sen descubrimento local nin conexión directa posible atopáronse no
noso descubrimento e conectaron entre eles polo noso relay. **Falta probala nun
servidor real con Let's Encrypt.**
