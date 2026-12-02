#!/bin/sh
# Proba a pila de produción (deploy/) en local e a actualización desde v0.5.0:
#
#  1. Servidor v0.5.0: deploy/ da etiqueta v0.5.0 coa imaxe publicada
#     (ghcr.io/lindae-coop/syncply-pairsrv:v0.5.0), init.sh desa versión,
#     SFTPGo cos usuarios de proba (dev/sftpgo-demo.json) e un cliente v0.5.0
#     (o paquete desa imaxe) nun Debian con systemd, vinculado por HTTPS e
#     sincronizando /comun.
#  2. Actualización como nas notas da versión: o deploy/ actual sobre o
#     mesmo directorio (.env e pairsrv.json non se tocan) e `make up`.
#     Comproba: SFTPGo parado, contas importadas cos contrasinais de sempre,
#     HTTPS nos dous dominios, web de ficheiros, panel e o cliente v0.5.0
#     sincronizando sen tocar nada.
#  3. Volta á v0.5.0 cos pasos do README (o cliente segue) e actualización
#     outra vez.
#  4. Instalación nova co deploy/ actual: sen SFTPGo, administrador de .env.
#
# Dominios *.internal con certificados da CA interna de Caddy (o cliente
# confía nela; sen SYNCPLY_DEV). Non *.localhost: curl resólveos sempre a
# 127.0.0.1 sen preguntar ao DNS. Non publica portos no equipo: todo vai pola
# rede dos contedores (os enderezos de Syncthing, descubrimento e relay de
# pairsrv.json cámbianse aos nomes dos servizos). KEEP=1 deixa todo en
# marcha ao rematar.
set -eu
cd "$(dirname "$0")/.."
repo=$PWD
work=$repo/.deploytest
old=v0.5.0
oldimg=ghcr.io/lindae-coop/syncply-pairsrv:$old
proj=syncply-deploytest
novo=syncply-deploytest-novo
client=syncply-deploytest-cliente
clientimg=localhost/syncply-installtest:latest

ok() { printf '  OK  %s\n' "$*"; }
fail() { printf 'ERRO: %s\n' "$*" >&2; exit 1; }
# Agarda (ata $1 s) a que se cumpra a orde.
wait_for() {
	t=$1; shift; i=0
	until "$@" >/dev/null 2>&1; do i=$((i + 1)); [ $i -lt "$t" ] || return 1; sleep 1; done
}
compose() { (cd "$1" && shift && podman-compose -f compose.yaml -f test.yaml "$@"); }
envval() { grep "^$2=" "$1/.env" | cut -d= -f2-; }
as_ana() { podman exec -u ana -w /home/ana -e XDG_RUNTIME_DIR=/run/user/1000 "$client" "$@"; }
# stproto na rede da pila (otp, blob, sftpgo-setup), co admin de .env. Entra
# na web por HTTPS, como os usuarios (as cookies son Secure).
stproto() {
	podman run --rm --network "${proj}_default" -v "$repo:/src:z" -w /src \
		-v "$work/ca.crt:/ca.crt:ro,z" -e SSL_CERT_FILE=/ca.crt -e PAIRSRV_URL=https://syncply.internal \
		-v syncply_gocache:/root/.cache/go-build -v syncply_gomod:/go/pkg/mod \
		-e SFTPGO_ADMIN_USER=admin -e SFTPGO_ADMIN_PASSWORD="$(envval "$work/srv" SFTPGO_ADMIN_PASSWORD)" \
		-e PAIRSRV_HOOK_TOKEN="$(envval "$work/srv" PAIRSRV_HOOK_TOKEN)" \
		docker.io/library/golang:1.27.4-alpine go run ./cmd/stproto "$@" 2>/dev/null | tail -1
}

cleanup() {
	[ "${KEEP:-}" = 1 ] && { echo "KEEP=1: todo segue en marcha ($work)"; return; }
	podman rm -f -t 2 "$client" >/dev/null 2>&1 || true
	for d in srv novo; do
		[ -f "$work/$d/test.yaml" ] && compose "$work/$d" --profile sftpgo down -v -t 2 >/dev/null 2>&1 || true
	done
	podman unshare rm -rf "$work" 2>/dev/null || rm -rf "$work"
}

# Copia de deploy/ para a proba: outro nome de proxecto, sen portos
# publicados (os Syncthing do equipo xa usan o 22000) e un ficheiro test.yaml
# con alias de rede para os dominios en Caddy.
prepare() { # dir proxecto dominio1 dominio2 [imaxe de pairsrv]
	sed -i "s/^name: syncply-server$/name: $2/" "$1/compose.yaml"
	awk '/^    ports:$/ {skip = 1; next} skip && /^      - / {next} {skip = 0; print}' "$1/compose.yaml" >"$1/c.tmp"
	mv "$1/c.tmp" "$1/compose.yaml"
	{
		echo "services:"
		echo "  caddy:"
		echo "    networks:"
		echo "      default:"
		echo "        aliases: [$3, $4]"
		echo "  pairsrv:"
		if [ -n "${5:-}" ]; then
			echo "    image: $5"
		else
			echo "    build:"
			echo "      context: $repo"
			echo "      dockerfile: deploy/Containerfile.pairsrv"
		fi
	} >"$1/test.yaml"
}

# Os clientes chegan a Syncthing, descubrimento e relay polos nomes dos
# servizos (o dominio é un alias de Caddy).
local_addresses() {
	sed -i -e "s#\(tcp\|quic\)://$2:22000#\1://syncthing:22000#g" \
		-e "s#https://$2:8443/#https://discosrv:8443/#" \
		-e "s#relay://$2:22067/#relay://relaysrv:22067/#" "$1/pairsrv.json"
}

caddy_ca() { # proxecto → CA raíz de Caddy por stdout
	wait_for 60 podman exec "$1_caddy_1" test -f /data/caddy/pki/authorities/local/root.crt ||
		fail "Caddy non creou a súa CA"
	podman exec "$1_caddy_1" cat /data/caddy/pki/authorities/local/root.crt
}

trap cleanup EXIT
cleanup
mkdir -p "$work/srv"
podman image exists "$clientimg" || podman build -q -t "$clientimg" -f dev/Containerfile.installtest dev >/dev/null

echo "### 1. Servidor $old con SFTPGo, usuarios e un cliente $old vinculado"
git archive "$old" deploy | tar -x -C "$work/srv" --strip-components=1
(cd "$work/srv" && ./init.sh syncply.internal nube.internal >/dev/null)
local_addresses "$work/srv" syncply.internal
prepare "$work/srv" "$proj" syncply.internal nube.internal "$oldimg"
podman pull -q "$oldimg" >/dev/null
compose "$work/srv" up -d >/dev/null 2>&1 || fail "non arranca a pila $old"
caddy_ca "$proj" >"$work/ca.crt"
stproto sftpgo-setup >/dev/null || fail "non se puido preparar SFTPGo"
wait_for 120 sh -c "podman logs ${proj}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv $old non arranca"
ok "pila $old en marcha; SFTPGo con alice e bob"

cid=$(podman create "$oldimg")
podman cp "$cid:/descargas/syncply-linux-amd64.tar.gz" "$work/syncply-$old.tar.gz"
podman rm "$cid" >/dev/null
podman run -d --name "$client" --hostname portatil-ana --systemd=always --network "${proj}_default" \
	-v "$work/syncply-$old.tar.gz:/tmp/syncply.tar.gz:ro,Z" "$clientimg" >/dev/null
wait_for 60 podman exec "$client" test -S /run/user/1000/bus || fail "o systemd de usuario non arrancou"
podman exec -i "$client" sh -c 'cat >/usr/local/share/ca-certificates/caddy-deploytest.crt &&
	update-ca-certificates 2>/dev/null >/dev/null' <"$work/ca.crt"
as_ana sh -c 'mkdir pkg && tar xzf /tmp/syncply.tar.gz -C pkg && pkg/syncply' >/dev/null
[ "$(as_ana systemctl --user is-active syncply.service)" = active ] || fail "o cliente non quedou en marcha"
ok "cliente $old instalado"

blob=$(stproto blob alice)
case "$blob" in syncply1:*) ;; *) fail "sen texto de vinculación: $blob" ;; esac
otp=$(stproto otp alice | cut -d' ' -f1)
as_ana env BLOB="$blob" OTP="$otp" bash -c '
set -eu
U=$(~/.local/share/syncply/bin/syncply open -print); B=${U%%/login*}
H=(-H "Origin: $B" -H "Sec-Fetch-Site: same-origin")
curl -sf -c /tmp/j -o /dev/null "$U"
curl -s -b /tmp/j "${H[@]}" --data-urlencode linktext="$BLOB" "$B/pair/check" | grep -q "Vas vincular.*syncply.internal.*alice" \
	|| { echo "ERRO: sen confirmación de syncply.internal como alice (HTTPS?)"; exit 1; }
r=$(curl -s -b /tmp/j -o /dev/null -w "%{redirect_url}" "${H[@]}" --data-urlencode linktext="$BLOB" \
	--data-urlencode otp="$OTP" --data-urlencode device=portátil-de-ana "$B/pair")
case "$r" in *ok=*) ;; *) echo "ERRO ao vincular: $r"; exit 1 ;; esac
for i in $(seq 1 30); do curl -s -b /tmp/j "$B/" | grep -q "sftpgo-folder-comun" && break; sleep 2; done
r=$(curl -s -b /tmp/j -o /dev/null -w "%{redirect_url}" "${H[@]}" --data-urlencode id=sftpgo-folder-comun \
	--data-urlencode path=/home/ana/syncply/comun "$B/accept")
case "$r" in *ok=*) ;; *) echo "ERRO ao aceptar /comun: $r"; exit 1 ;; esac' || fail "vinculación"
ok "vinculado por HTTPS (https://syncply.internal) e /comun aceptado"

st="${proj}_syncthing_1"
podman exec -u 1000 "$st" sh -c 'mkdir -p /srv/sftpgo/data/shared/comun && echo antes >/srv/sftpgo/data/shared/comun/antes.txt'
wait_for 90 as_ana test -f syncply/comun/antes.txt || fail "antes.txt non chegou ao cliente"
as_ana sh -c 'echo cliente >syncply/comun/cliente-antes.txt'
wait_for 90 podman exec "$st" test -f /srv/sftpgo/data/shared/comun/cliente-antes.txt || fail "o ficheiro do cliente non chegou ao servidor"
ok "sincroniza nos dous sentidos"

# Actualiza $work/srv ao deploy/ actual como nas notas da versión (make up)
# e comproba que SFTPGo desaparece e que se importan as contas.
upgrade() {
	for f in compose.yaml Caddyfile Makefile init.sh Containerfile.pairsrv README.md; do cp "deploy/$f" "$work/srv/$f"; done
	prepare "$work/srv" "$proj" syncply.internal nube.internal
	make -s -C "$work/srv" up COMPOSE="podman-compose -f compose.yaml -f test.yaml" >"$work/up.log" 2>&1 ||
		{ tail -30 "$work/up.log"; fail "make up"; }
	[ -z "$(podman ps -a --filter "name=${proj}_sftpgo" --format '{{.Names}}')" ] || fail "o contedor de SFTPGo segue aí"
	ok "SFTPGo parado e borrado (o volume sftpgo-lib consérvase)"
	wait_for 120 sh -c "podman logs ${proj}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv novo non arranca"
	podman logs "${proj}_pairsrv_1" 2>&1 | grep -q "importado SFTPGo: 2 usuarios, 1 grupos" ||
		{ podman logs "${proj}_pairsrv_1" 2>&1 | tail -20; fail "sen importación de SFTPGo"; }
	ok "contas de SFTPGo importadas"
}

echo "### 2. Actualizar ao deploy/ actual (make up)"
echo "  (compilando a imaxe de pairsrv cos clientes: uns minutos)"
upgrade

adminpw=$(envval "$work/srv" SFTPGO_ADMIN_PASSWORD)
as_ana env PW="$adminpw" bash -c '
set -eu
for d in syncply.internal nube.internal; do
	for i in $(seq 1 30); do curl -sf -o /dev/null "https://$d/healthz" && break; sleep 1; done
	curl -sS -f -o /dev/null "https://$d/healthz" || { echo "ERRO: HTTPS en $d"; exit 1; }
done
echo "  OK  HTTPS nos dous dominios coa CA do sistema"
O=https://nube.internal; H=(-H "Origin: $O")
r=$(curl -s -c /tmp/n -o /dev/null -w "%{http_code} %{redirect_url}" "${H[@]}" \
	--data-urlencode user=alice --data-urlencode password=alice-dev-NON-USAR-EN-PRODUCION "$O/login")
case "$r" in 303*) ;; *) echo "ERRO: alice non entra co contrasinal de SFTPGo ($r)"; exit 1 ;; esac
# /comun é o recurso (/ficheiros/<id na BD>/) cos ficheiros sincronizados.
D=
for p in $(curl -s -b /tmp/n -L "$O/" | grep -o "href=\"/ficheiros/[0-9]*/\"" | cut -d\" -f2); do
	curl -s -b /tmp/n "$O$p" | grep -q "cliente-antes.txt" && D=$p
done
[ -n "$D" ] || { echo "ERRO: /ficheiros/ non mostra /comun cos seus ficheiros"; exit 1; }
echo "  OK  alice entra en https://nube.internal co contrasinal de SFTPGo e ve /comun"
echo "subido pola web" >/tmp/web.txt
r=$(curl -s -b /tmp/n -o /dev/null -w "%{http_code}" "${H[@]}" -F ficheiro=@/tmp/web.txt "$O$D?accion=subir")
[ "$r" = 303 ] || { echo "ERRO ao subir pola web: HTTP $r"; exit 1; }
for i in $(seq 1 30); do [ -f ~/syncply/comun/web.txt ] && break; sleep 1; done
[ -f ~/syncply/comun/web.txt ] || { echo "ERRO: o ficheiro subido pola web non chegou ao cliente"; exit 1; }
echo "  OK  subido pola web e recibido no cliente v0.5.0 (${i} s)"
r=$(curl -s -o /dev/null -w "%{http_code}" -H "Origin: https://syncply.internal" \
	--data-urlencode user=bob --data-urlencode password=bob-dev-NON-USAR-EN-PRODUCION https://syncply.internal/login)
[ "$r" = 303 ] || { echo "ERRO: bob non entra ($r)"; exit 1; }
echo "  OK  bob entra co contrasinal de SFTPGo"
r=$(curl -s -c /tmp/a -o /dev/null -w "%{http_code}" "${H[@]}" --data-urlencode user=admin --data-urlencode password="$PW" "$O/admin/login")
[ "$r" = 303 ] && curl -s -b /tmp/a "$O/admin/" | grep -q alice || { echo "ERRO: o administrador non entra no panel ($r)"; exit 1; }
echo "  OK  panel co administrador e contrasinal de SFTPGo"
echo cliente >~/syncply/comun/cliente-despois.txt
U=$(~/.local/share/syncply/bin/syncply open -print); B=${U%%/login*}
curl -sf -c /tmp/j -o /dev/null "$U"
curl -s -b /tmp/j "$B/devices" | grep -q "portátil-de-ana" || { echo "ERRO: o cliente non ve os seus equipos"; exit 1; }
echo "  OK  o cliente v0.5.0 ve «Os meus equipos» (API de pairsrv compatible)"' || fail "despois de actualizar"
wait_for 90 podman exec "$st" test -f /srv/sftpgo/data/shared/comun/cliente-despois.txt || fail "o ficheiro do cliente non chegou ao servidor"
ok "o cliente segue enviando ao servidor"
case "$(stproto otp alice)" in [0-9][0-9][0-9][0-9][0-9][0-9]*) ok "código de vinculación en /vincular" ;; *) fail "sen código en /vincular" ;; esac

echo "### 3. Volver á v0.5.0 (pasos do README) e actualizar outra vez"
make -s -C "$work/srv" down COMPOSE="podman-compose -f compose.yaml -f test.yaml" >/dev/null 2>&1
compose "$work/srv" run --rm --no-deps --entrypoint sh pairsrv -c \
	'mv /state/state.json.migrado /state/state.json && for f in /state/syncply.db*; do mv "$f" "$f.v0.6"; done' >/dev/null 2>&1 ||
	fail "non se puido recuperar state.json"
git archive "$old" deploy | tar -x -C "$work/srv" --strip-components=1
prepare "$work/srv" "$proj" syncply.internal nube.internal "$oldimg"
compose "$work/srv" up -d >/dev/null 2>&1 || fail "non arranca a pila $old"
wait_for 120 sh -c "podman logs ${proj}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv $old non arranca"
podman exec -u 1000 "$st" sh -c 'echo volta >/srv/sftpgo/data/shared/comun/volta.txt'
wait_for 90 as_ana test -f syncply/comun/volta.txt || fail "despois de volver á $old, volta.txt non chegou ao cliente"
case "$(stproto otp alice)" in [0-9][0-9][0-9][0-9][0-9][0-9]*) ;; *) fail "alice non entra na web $old" ;; esac
ok "$old de novo: o cliente segue sincronizando e alice entra co contrasinal de SFTPGo"
upgrade
podman exec -u 1000 "$st" sh -c 'echo outra >/srv/sftpgo/data/shared/comun/outra-vez.txt'
wait_for 90 as_ana test -f syncply/comun/outra-vez.txt || fail "despois de actualizar outra vez, o ficheiro non chegou ao cliente"
ok "actualizado outra vez: o cliente segue sincronizando"

echo "### 4. Instalación nova co deploy/ actual"
mkdir -p "$work/novo"
for f in compose.yaml Caddyfile Makefile init.sh Containerfile.pairsrv; do cp "deploy/$f" "$work/novo/$f"; done
(cd "$work/novo" && ./init.sh novo.internal nube-novo.internal >/dev/null)
grep -q '"sftpgo"' "$work/novo/pairsrv.json" && fail "init.sh aínda escribe a sección sftpgo"
local_addresses "$work/novo" novo.internal
prepare "$work/novo" "$novo" novo.internal nube-novo.internal
make -s -C "$work/novo" up COMPOSE="podman-compose -f compose.yaml -f test.yaml" >"$work/up-novo.log" 2>&1 ||
	{ tail -30 "$work/up-novo.log"; fail "make up (instalación nova)"; }
[ -z "$(podman ps -a --filter "name=${novo}_sftpgo" --format '{{.Names}}')" ] || fail "a instalación nova arranca SFTPGo"
wait_for 60 sh -c "podman logs ${novo}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv non arranca na instalación nova"
podman logs "${novo}_pairsrv_1" 2>&1 | grep -q 'creado o administrador "admin"' || fail "non se creou o administrador de .env"
caddy_ca "$novo" >"$work/novo-ca.crt"
r=$(podman run --rm --network "${novo}_default" -v "$work/novo-ca.crt:/ca.crt:ro,Z" "$clientimg" \
	curl -s --cacert /ca.crt -o /dev/null -w "%{http_code}" -H "Origin: https://nube-novo.internal" \
	--data-urlencode user=admin --data-urlencode password="$(envval "$work/novo" SFTPGO_ADMIN_PASSWORD)" \
	https://nube-novo.internal/admin/login)
[ "$r" = 303 ] || fail "o administrador de .env non entra no panel ($r)"
sleep 5
[ "$(podman inspect -f '{{.RestartCount}}' "${novo}_pairsrv_1")" = 0 ] || fail "pairsrv reiniciouse"
ok "sen SFTPGo; o administrador de .env entra no panel por HTTPS"

echo
echo "Despregamento e actualización desde $old: todo correcto."
