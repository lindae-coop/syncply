# Servidor syncply en produción. Ver README.md.
COMPOSE ?= podman-compose
-include .env
# Versión dos clientes que leva a imaxe de pairsrv.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: help up down logs admin-password build ps

help:
	@echo "./init.sh DOMINIO_SYNCPLY DOMINIO_NUBE - crea .env e pairsrv.json (unha vez)"
	@echo "make up            - compila pairsrv (cos paquetes do cliente) e arranca todo"
	@echo "make admin-password U=admin - crea un administrador do panel ou cambia o seu contrasinal"
	@echo "make logs | ps | down"

# migrar-env.sh adapta o .env das versións anteriores antes de arrancar.
up:
	@test -f .env -a -f pairsrv.json || { echo "falta .env ou pairsrv.json: executa ./init.sh"; exit 1; }
	./migrar-env.sh
	SYNCPLY_VERSION=$(VERSION) $(COMPOSE) up -d --build

build:
	SYNCPLY_VERSION=$(VERSION) $(COMPOSE) build pairsrv

# Crea un administrador do panel ou cambia o seu contrasinal (pídeo sen
# mostralo). Co servizo en marcha.
admin-password:
	@[ -n "$(U)" ] || { echo "uso: make admin-password U=nome" >&2; exit 2; }
	@printf 'Novo contrasinal para %s: ' "$(U)"; stty -echo; read -r p; stty echo; echo; \
	printf '%s\n' "$$p" | $(COMPOSE) exec -T pairsrv /usr/local/bin/pairsrv admin-password -db /state/syncply.db "$(U)"

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

down:
	$(COMPOSE) down
