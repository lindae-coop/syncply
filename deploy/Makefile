# Servidor syncply en produción. Ver README.md.
COMPOSE ?= podman-compose
-include .env
# Versión dos clientes que leva a imaxe de pairsrv.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: help up down logs setup-sftpgo admin-password build ps

help:
	@echo "./init.sh DOMINIO_SYNCPLY DOMINIO_NUBE - crea .env e pairsrv.json (unha vez)"
	@echo "make up            - compila pairsrv (cos paquetes do cliente) e arranca todo"
	@echo "make admin-password U=admin - crea un administrador do panel ou cambia o seu contrasinal"
	@echo "make logs | ps | down"

# Desde v0.6.0 SFTPGo non se usa (perfil sftpgo en compose.yaml). Se vén
# dunha versión anterior, párase antes de arrancar (que ninguén cambie nada
# nel despois de que pairsrv importe as contas) e bórrase despois: con
# podman-compose os contedores anteriores dependen del (--requires) e non se
# pode borrar ata que up os recrea. Parado non abonda: podman trata
# unless-stopped coma always e arrancaríao ao reiniciar o equipo.
up:
	@test -f .env -a -f pairsrv.json || { echo "falta .env ou pairsrv.json: executa ./init.sh"; exit 1; }
	-@$(COMPOSE) --profile sftpgo stop sftpgo >/dev/null 2>&1
	SYNCPLY_VERSION=$(VERSION) $(COMPOSE) up -d --build
	-@$(COMPOSE) --profile sftpgo down sftpgo >/dev/null 2>&1

build:
	SYNCPLY_VERSION=$(VERSION) $(COMPOSE) build pairsrv

# Crea un administrador do panel ou cambia o seu contrasinal (pídeo sen
# mostralo). Co servizo en marcha.
admin-password:
	@[ -n "$(U)" ] || { echo "uso: make admin-password U=nome" >&2; exit 2; }
	@printf 'Novo contrasinal para %s: ' "$(U)"; stty -echo; read -r p; stty echo; echo; \
	printf '%s\n' "$$p" | $(COMPOSE) exec -T pairsrv /usr/local/bin/pairsrv admin-password -db /state/syncply.db "$(U)"

# Ata v0.5.x preparaba SFTPGo. Consérvase para quen o teña en scripts.
setup-sftpgo:
	@echo "Desde v0.6.0 non fai falta: as contas están en Syncply (panel /admin/)."

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

down:
	$(COMPOSE) down
