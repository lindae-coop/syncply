#!/bin/sh
# Proba a pila de produción (deploy/) en local e a actualización desde v0.7.0:
#
#  1. Servidor v0.7.0: deploy/ da etiqueta v0.7.0 coa imaxe publicada
#     (ghcr.io/lindae-coop/syncply-pairsrv:v0.7.0), init.sh desa versión,
#     contas de proba creadas no panel (dev/demo.json) e un cliente v0.7.0
#     (o paquete desa imaxe) nun Debian con systemd, vinculado por HTTPS e
#     sincronizando o recurso comun.
#  2. Actualización como nas notas da versión: o deploy/ actual sobre o
#     mesmo directorio (.env e pairsrv.json son os de v0.7.0) e `make up`.
#     Comproba: .env sen cambios, HTTPS nos dous dominios, contrasinais, web
#     de ficheiros, ligazóns públicas (migración 0005), panel e o cliente
#     v0.7.0 sincronizando sen tocar nada.
#  3. Instalación nova co deploy/ actual: administrador de .env.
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
old=v0.7.0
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
# Contrasinal do administrador de .env (ADMIN_PASSWORD; ata v0.6.x,
# SFTPGO_ADMIN_PASSWORD).
adminpw() {
	if grep -q '^ADMIN_PASSWORD=' "$1/.env"; then envval "$1" ADMIN_PASSWORD; else envval "$1" SFTPGO_ADMIN_PASSWORD; fi
}
as_ana() { podman exec -u ana -w /home/ana -e XDG_RUNTIME_DIR=/run/user/1000 "$client" "$@"; }
# stproto na rede da pila (seed, otp, blob), co admin de .env. Entra na web
# por HTTPS, como os usuarios (as cookies son Secure).
stproto() {
	podman run --rm --network "${proj}_default" -v "$repo:/src:z" -w /src \
		-v "$work/ca.crt:/ca.crt:ro,z" -e SSL_CERT_FILE=/ca.crt -e PAIRSRV_URL=https://syncply.internal \
		-v syncply_gocache:/root/.cache/go-build -v syncply_gomod:/go/pkg/mod \
		-e PAIRSRV_ADMIN_USER=admin -e PAIRSRV_ADMIN_PASSWORD="$(adminpw "$work/srv")" \
		docker.io/library/golang:1.27.4-alpine go run ./cmd/stproto "$@" 2>>"$work/stproto.log" | tail -1
}

cleanup() {
	[ "${KEEP:-}" = 1 ] && { echo "KEEP=1: todo segue en marcha ($work)"; return; }
	podman rm -f -t 2 "$client" >/dev/null 2>&1 || true
	for d in srv novo; do
		[ -f "$work/$d/test.yaml" ] && compose "$work/$d" down -v -t 2 >/dev/null 2>&1 || true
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

echo "### 1. Servidor $old con contas e un cliente $old vinculado"
git archive "$old" deploy | tar -x -C "$work/srv" --strip-components=1
(cd "$work/srv" && ./init.sh syncply.internal nube.internal >/dev/null)
local_addresses "$work/srv" syncply.internal
prepare "$work/srv" "$proj" syncply.internal nube.internal "$oldimg"
podman pull -q "$oldimg" >/dev/null
compose "$work/srv" up -d >"$work/up-old.log" 2>&1 || { tail -30 "$work/up-old.log"; fail "non arranca a pila $old"; }
caddy_ca "$proj" >"$work/ca.crt"
wait_for 120 sh -c "podman logs ${proj}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv $old non arranca"
case "$(stproto seed)" in *"usuario bob"*) ;; *) tail -5 "$work/stproto.log"; fail "non se puideron crear as contas no panel de $old" ;; esac
ok "pila $old en marcha; alice e bob creados no panel"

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
case "$blob" in syncply1:*) ;; *) tail -5 "$work/stproto.log"; fail "sen texto de vinculación: $blob" ;; esac
otp=$(stproto otp alice | cut -d' ' -f1)
# O ID de Syncthing de comun é aleatorio: búscase pola etiqueta na lista de
# ofertas da web local.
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
fid=
for i in $(seq 1 30); do
	fid=$(curl -s -b /tmp/j "$B/" | tr -d "\n" | grep -o "class=\"name\">comun</span></div> *<a class=\"icona primary\" href=\"/browse?elixir=[a-z0-9-]*" | sed "s/.*elixir=//") || true
	[ -n "$fid" ] && break; sleep 2
done
[ -n "$fid" ] || { echo "ERRO: o servidor non ofrece comun"; exit 1; }
r=$(curl -s -b /tmp/j -o /dev/null -w "%{redirect_url}" "${H[@]}" --data-urlencode id="$fid" \
	--data-urlencode path=/home/ana/syncply/comun "$B/accept")
case "$r" in *ok=*) ;; *) echo "ERRO ao aceptar comun: $r"; exit 1 ;; esac' || fail "vinculación"
ok "vinculado por HTTPS (https://syncply.internal) e comun aceptado"

st="${proj}_syncthing_1"
podman exec -u 1000 "$st" sh -c 'mkdir -p /srv/syncply/data/grupos/comun && echo antes >/srv/syncply/data/grupos/comun/antes.txt'
wait_for 90 as_ana test -f syncply/comun/antes.txt || fail "antes.txt non chegou ao cliente"
as_ana sh -c 'echo cliente >syncply/comun/cliente-antes.txt'
wait_for 90 podman exec "$st" test -f /srv/syncply/data/grupos/comun/cliente-antes.txt || fail "o ficheiro do cliente non chegou ao servidor"
ok "sincroniza nos dous sentidos"

echo "### 2. Actualizar ao deploy/ actual (make up)"
echo "  (compilando a imaxe de pairsrv cos clientes: uns minutos)"
cp "$work/srv/.env" "$work/env-old"
for f in compose.yaml Caddyfile Makefile init.sh migrar-env.sh Containerfile.pairsrv README.md; do cp "deploy/$f" "$work/srv/$f"; done
prepare "$work/srv" "$proj" syncply.internal nube.internal
make -s -C "$work/srv" up COMPOSE="podman-compose -f compose.yaml -f test.yaml" >"$work/up.log" 2>&1 ||
	{ tail -30 "$work/up.log"; fail "make up"; }
cmp -s "$work/srv/.env" "$work/env-old" || fail "make up cambiou .env"
grep -q 'migrado' "$work/up.log" && fail "make up migrou .env"
ok ".env sen cambios"
wait_for 120 sh -c "podman logs ${proj}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv novo non arranca"
podman exec "$st" sh -c 'grep -q "path=\"/srv/syncply/data/grupos/comun\"" /var/syncthing/config/config.xml' ||
	{ podman exec "$st" grep 'path=' /var/syncthing/config/config.xml; fail "o Syncthing do servidor non usa /srv/syncply/data"; }
podman exec "$st" grep -q '/srv/sftpgo/' /var/syncthing/config/config.xml && fail "quedan rutas /srv/sftpgo/ no Syncthing do servidor"
ok "recursos en /srv/syncply/data (Syncthing do servidor)"

adminpw=$(adminpw "$work/srv")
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
case "$r" in 303*) ;; *) echo "ERRO: alice non entra co seu contrasinal ($r)"; exit 1 ;; esac
# comun é un recurso (/ficheiros/<id na BD>/) cos ficheiros sincronizados.
D=
for p in $(curl -s -b /tmp/n -L "$O/" | grep -o "href=\"/ficheiros/[0-9]*/\"" | cut -d\" -f2); do
	curl -s -b /tmp/n "$O$p" | grep -q "cliente-antes.txt" && D=$p
done
[ -n "$D" ] || { echo "ERRO: /ficheiros/ non mostra comun cos seus ficheiros"; exit 1; }
echo "  OK  alice entra en https://nube.internal e ve comun cos ficheiros de antes"
echo "subido pola web" >/tmp/web.txt
r=$(curl -s -b /tmp/n -o /dev/null -w "%{http_code}" "${H[@]}" -F ficheiro=@/tmp/web.txt "$O$D?accion=subir")
[ "$r" = 303 ] || { echo "ERRO ao subir pola web: HTTP $r"; exit 1; }
for i in $(seq 1 30); do [ -f ~/syncply/comun/web.txt ] && break; sleep 1; done
[ -f ~/syncply/comun/web.txt ] || { echo "ERRO: o ficheiro subido pola web non chegou ao cliente"; exit 1; }
echo "  OK  subido pola web e recibido no cliente v0.7.0 (${i} s)"
# Ligazón pública (migración 0005): créaa alice e descárgase sen sesión.
L=$(curl -s -b /tmp/n "${H[@]}" --data-urlencode dias=7 "$O${D}web.txt?accion=compartir" | grep -o "https://nube.internal/p/[A-Za-z0-9_-]*" | head -1)
[ -n "$L" ] || { echo "ERRO: non se creou a ligazón pública"; exit 1; }
[ "$(curl -s "$L?descargar=1")" = "subido pola web" ] || { echo "ERRO: a ligazón pública non descarga o ficheiro"; exit 1; }
curl -s -b /tmp/n "$O/ficheiros/ligazons" | grep -q "web.txt" || { echo "ERRO: a ligazón non aparece en As miñas ligazóns"; exit 1; }
echo "  OK  ligazón pública creada por alice e descargada sen sesión"
r=$(curl -s -o /dev/null -w "%{http_code}" -H "Origin: https://syncply.internal" \
	--data-urlencode user=bob --data-urlencode password=bob-dev-NON-USAR-EN-PRODUCION https://syncply.internal/login)
[ "$r" = 303 ] || { echo "ERRO: bob non entra ($r)"; exit 1; }
echo "  OK  bob entra co seu contrasinal"
r=$(curl -s -c /tmp/a -o /dev/null -w "%{http_code}" "${H[@]}" --data-urlencode user=admin --data-urlencode password="$PW" "$O/admin/login")
[ "$r" = 303 ] && curl -s -b /tmp/a "$O/admin/" | grep -q alice || { echo "ERRO: o administrador non entra no panel ($r)"; exit 1; }
curl -s -b /tmp/a "$O/admin/" | grep -q "/srv/syncply/data/grupos/comun" || { echo "ERRO: o panel non mostra a ruta nova"; exit 1; }
echo "  OK  panel co administrador de sempre; rutas en /srv/syncply/data"
echo cliente >~/syncply/comun/cliente-despois.txt
U=$(~/.local/share/syncply/bin/syncply open -print); B=${U%%/login*}
curl -sf -c /tmp/j -o /dev/null "$U"
curl -s -b /tmp/j "$B/devices" | grep -q "portátil-de-ana" || { echo "ERRO: o cliente non ve os seus equipos"; exit 1; }
echo "  OK  o cliente v0.7.0 ve «Os meus equipos» (API de pairsrv compatible)"' || fail "despois de actualizar"
wait_for 90 podman exec "$st" test -f /srv/syncply/data/grupos/comun/cliente-despois.txt || fail "o ficheiro do cliente non chegou ao servidor"
podman exec -u 1000 "$st" sh -c 'echo despois >/srv/syncply/data/grupos/comun/servidor-despois.txt'
wait_for 90 as_ana test -f syncply/comun/servidor-despois.txt || fail "o ficheiro do servidor non chegou ao cliente"
as_ana test -f syncply/comun/antes.txt || fail "o cliente perdeu antes.txt"
ok "o cliente segue sincronizando nos dous sentidos e conserva os ficheiros"
case "$(stproto otp alice)" in [0-9][0-9][0-9][0-9][0-9][0-9]*) ok "código de vinculación en /vincular" ;; *) fail "sen código en /vincular" ;; esac
# make up outra vez: nada que migrar.
make -s -C "$work/srv" up COMPOSE="podman-compose -f compose.yaml -f test.yaml" >"$work/up2.log" 2>&1 ||
	{ tail -30 "$work/up2.log"; fail "make up (segunda vez)"; }
grep -q 'migrado' "$work/up2.log" && fail "make up migrou .env outra vez"
ok "make up outra vez: nada que migrar"

echo "### 3. Instalación nova co deploy/ actual"
mkdir -p "$work/novo"
for f in compose.yaml Caddyfile Makefile init.sh migrar-env.sh Containerfile.pairsrv; do cp "deploy/$f" "$work/novo/$f"; done
(cd "$work/novo" && ./init.sh novo.internal nube-novo.internal >/dev/null)
grep -qi 'sftpgo' "$work/novo/.env" "$work/novo/pairsrv.json" && fail "init.sh aínda escribe algo de SFTPGo"
local_addresses "$work/novo" novo.internal
prepare "$work/novo" "$novo" novo.internal nube-novo.internal
make -s -C "$work/novo" up COMPOSE="podman-compose -f compose.yaml -f test.yaml" >"$work/up-novo.log" 2>&1 ||
	{ tail -30 "$work/up-novo.log"; fail "make up (instalación nova)"; }
wait_for 60 sh -c "podman logs ${novo}_pairsrv_1 2>&1 | grep -q 'pairsrv escoitando'" || fail "pairsrv non arranca na instalación nova"
podman logs "${novo}_pairsrv_1" 2>&1 | grep -q 'creado o administrador "admin"' || fail "non se creou o administrador de .env"
caddy_ca "$novo" >"$work/novo-ca.crt"
r=$(podman run --rm --network "${novo}_default" -v "$work/novo-ca.crt:/ca.crt:ro,Z" "$clientimg" \
	curl -s --cacert /ca.crt -o /dev/null -w "%{http_code}" -H "Origin: https://nube-novo.internal" \
	--data-urlencode user=admin --data-urlencode password="$(envval "$work/novo" ADMIN_PASSWORD)" \
	https://nube-novo.internal/admin/login)
[ "$r" = 303 ] || fail "o administrador de .env non entra no panel ($r)"
sleep 5
[ "$(podman inspect -f '{{.RestartCount}}' "${novo}_pairsrv_1")" = 0 ] || fail "pairsrv reiniciouse"
ok "o administrador de .env entra no panel por HTTPS"

echo
echo "Despregamento e actualización desde $old: todo correcto."
