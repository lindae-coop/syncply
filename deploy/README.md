# Servidor Syncply en produción

SFTPGo + Syncthing + pairsrv en contedores, detrás de **Caddy** (HTTPS
automático con Let's Encrypt). Funciona con `podman-compose` ou con
`docker compose` (`make … COMPOSE="docker compose"`).

| Servizo   | Exposto                       | Para que                                            |
|-----------|-------------------------------|-----------------------------------------------------|
| caddy     | 80, 443/tcp                   | `https://DOMINIO_SYNCPLY` → pairsrv; `https://DOMINIO_SFTPGO` → SFTPGo |
| syncthing | 22000/tcp e 22000/udp         | conexións dos clientes (`tcp://` e `quic://DOMINIO_SYNCPLY:22000`) |
| sftpgo    | 2022/tcp                      | SFTP                                                |
| discosrv  | 8443/tcp                      | descubrimento global propio (P2P)                   |
| relaysrv  | 22067/tcp                     | relay propio, só con token (P2P)                    |
| pairsrv   | —                             | só a través de Caddy; `:8081` (avisos de SFTPGo) só na rede interna |

A API de Syncthing está só nun **socket Unix** dentro do seu volume, con API
key. Os tres servizos usan o UID/GID 1000.

## Requisitos

- Un servidor Linux con `podman` + `podman-compose` (ou Docker).
- Dous nomes DNS apuntando a el (p. ex. `syncply.example.org` para a
  vinculación e `nube.example.org` para a nube) **antes de arrancar**: Caddy
  pide os certificados ao arrancar. Desde v0.6.0 os dous serven a mesma web
  de pairsrv (o segundo era o de SFTPGo: os usuarios seguen entrando no
  enderezo de sempre).
- Portos abertos no cortalumes: 80/tcp, 443/tcp, 22000/tcp, 22000/udp,
  2022/tcp, 8443/tcp, 22067/tcp.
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
make setup-sftpgo             # grupo "syncthing" e aviso de SFTPGo a pairsrv
```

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
contrasinal do administrador de SFTPGo. Non sobrescribe ficheiros que xa
existan. `make setup-sftpgo` pódese repetir: non toca o que xa existe.

## Dar de alta usuarios

No **panel de administración**, `https://DOMINIO/admin/` (calquera dos dous
dominios). O primeiro administrador é o de `.env` (`SFTPGO_ADMIN_USER` e
`SFTPGO_ADMIN_PASSWORD`): créase ao arrancar se aínda non hai ningún. Nas
instalacións que viñan de SFTPGo impórtanse os seus administradores,
usuarios, grupos e recursos ao arrancar a v0.6.0 (ver
[PLAN-SEN-SFTPGO.md](../PLAN-SEN-SFTPGO.md)), cos mesmos contrasinais.

O panel crea usuarios, grupos cun recurso compartido cada un (en
`/srv/sftpgo/data/grupos/<grupo>`), decide quen está en cada grupo e
desactiva usuarios. Desactívase con `"admin": {"disabled": true}` en
`pairsrv.json`.

O usuario entra co seu usuario e contrasinal en `https://DOMINIO`: alí ten
os seus ficheiros, a descarga do cliente, o texto e o código de vinculación,
e os seus equipos.

## Contrasinais e segredos (`.env`)

| Variable                | Uso                                                       |
|-------------------------|-----------------------------------------------------------|
| `SFTPGO_ADMIN_USER`, `SFTPGO_ADMIN_PASSWORD` | administrador inicial do panel (e de SFTPGo). Só se usan para **crealo** se aínda non hai ningún |
| `ST_APIKEY`             | API key do Syncthing do servidor (só a usa pairsrv)       |
| `PAIRSRV_HOOK_TOKEN`    | aviso de SFTPGo a pairsrv                                 |
| `RELAY_TOKEN`           | acceso ao relay (tamén está en `pairsrv.json`)            |

- **Garda `.env`** nun xestor de contrasinais ou xunto ás copias.
- **Cambiar o contrasinal dun administrador do panel (ou crear outro):**
  `make admin-password U=admin` (pide o contrasinal sen mostralo). Cambiar
  `SFTPGO_ADMIN_PASSWORD` en `.env` non cambia o dun administrador que xa
  existe.
- **`ST_APIKEY`:** pódese cambiar en `.env` e `make up` (Syncthing e pairsrv
  len o novo valor ao arrancar).
- **`PAIRSRV_HOOK_TOKEN`:** ao cambialo, hai que cambiar tamén a cabeceira
  `Authorization` da acción de eventos `pairsrv-sync` na WebAdmin
  (`make setup-sftpgo` non modifica o que xa existe). Mentres non coincidan,
  os cambios de usuarios chegan só coa reconciliación periódica (5 min).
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
| `data`          | ficheiros dos usuarios                                   |
| `sftpgo-lib`    | BD de SFTPGo (usuarios, grupos, permisos)                |
| `syncthing`     | **identidade do servidor** (certificado = Device ID) e índices |
| `pairsrv-state` | `syncply.db` (SQLite): equipos vinculados, tokens e segredos dos códigos |
| `discosrv`, `relaysrv` | certificados (Device ID fixados nos clientes)     |

`syncply.db` usa o modo WAL: cópiaa co servizo parado (`podman-compose stop
pairsrv`) ou con `sqlite3 syncply.db ".backup copia.db"`, xunto cos ficheiros
`syncply.db-wal` e `-shm` se se copia en quente sen `.backup`. Desde v0.6.0
substitúe o `state.json` anterior, que se importa ao arrancar e queda coma
`state.json.migrado`.

Se se perde o volume `syncthing`, o servidor ten outro Device ID e os
clientes rexéitano: todos terían que volver vincular. Garda tamén `.env` e
`pairsrv.json`.

## Datos dos usuarios nun directorio do equipo

Por defecto os ficheiros van no volume `data`. Para telos nun directorio do
equipo (máis doado de copiar ou de poñer noutro disco), cambia en
`compose.yaml`, nos servizos `sftpgo` e `syncthing`, a liña
`- data:/srv/sftpgo/data` por:

```yaml
      - /srv/syncply-datos:/srv/sftpgo/data:z
```

O directorio ten que pertencer ao UID/GID 1000 **dentro dos contedores**:

```sh
sudo mkdir -p /srv/syncply-datos
sudo chown 1000:1000 /srv/syncply-datos                # Docker ou Podman con root
podman unshare chown 1000:1000 /srv/syncply-datos      # Podman rootless (directorio do teu usuario)
```

A ruta de dentro (`/srv/sftpgo/data`) non se cambia: é a que gardan SFTPGo e
Syncthing. Para mover datos existentes, para os servizos (`make down`),
copia o contido do volume (`podman volume mount` ou un contedor temporal) e
arranca de novo.

## Actualizar

```sh
git pull && cd deploy && make up
```

Antes de cambiar a versión de SFTPGo, revisar `internal/sftpgo` (le a súa BD
directamente).

## Estado e logs

```sh
make ps                                  # contedores e portos
make logs                                # todos os servizos
podman-compose logs -f pairsrv           # un servizo: caddy, sftpgo, syncthing, discosrv, relaysrv, pairsrv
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
  `https://`; agarda a Syncthing, a SFTPGo e aos certificados de discosrv e
  relaysrv ata 2 minutos e despois sae (reinicia só).
- **A web non acepta o usuario:** o contrasinal compróbase con SFTPGo; o
  usuario ten que estar activo e, se ten 2FA en SFTPGo, a web pídeo.
- **O usuario non ve recursos:** grupo primario `syncthing`, almacenamento en
  disco local e permiso de escritura completo no recurso (só lectura non se
  ofrece). Os cambios en usuarios e grupos aplícanse en ~1 s; os de
  cartafoles virtuais (ruta), coa reconciliación (5 min).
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

Nos equipos dos usuarios: en Linux, `./install.sh --uninstall` desde o
paquete descargado (non se copia ao instalar); en Windows, desde
«Aplicacións instaladas». Os dous conservan as carpetas sincronizadas e a
configuración. Convén revogar antes o equipo desde «Os meus equipos».

## Probado

Esta pila verificouse en local con dominios `*.localhost` (CA interna de
Caddy): arranque, API de Syncthing no socket, `setup-sftpgo`, aviso de
SFTPGo → pairsrv, vinculación dun cliente do paquete de Linux por HTTPS
(sen `SYNCPLY_DEV`) e sincronización nos dous sentidos. P2P: dous clientes sen
descubrimento local nin conexión directa posible atopáronse no noso
descubrimento e conectaron entre eles polo noso relay. **Falta probala nun
servidor real con Let's Encrypt.**
