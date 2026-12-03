#!/bin/sh
# Migra o .env das versións anteriores (execútao `make up`; pódese repetir):
#   v0.7.0: SFTPGO_DOMAIN → NUBE_DOMAIN, SFTPGO_ADMIN_USER → ADMIN_USER,
#           SFTPGO_ADMIN_PASSWORD → ADMIN_PASSWORD; sae PAIRSRV_HOOK_TOKEN
#           (os avisos de SFTPGo).
set -eu
cd "$(dirname "$0")"
[ -f .env ] || exit 0

has() { grep -q "^$1=" .env; }
changed=
for pair in SFTPGO_DOMAIN:NUBE_DOMAIN SFTPGO_ADMIN_USER:ADMIN_USER SFTPGO_ADMIN_PASSWORD:ADMIN_PASSWORD; do
	old=${pair%%:*} new=${pair#*:}
	if has "$old"; then
		if has "$new"; then
			sed -i "/^$old=/d" .env # xa migrado a man: quitar o vello
		else
			sed -i "s/^$old=/$new=/" .env
		fi
		changed="$changed $old→$new"
	fi
done
if has PAIRSRV_HOOK_TOKEN; then
	sed -i '/^PAIRSRV_HOOK_TOKEN=/d' .env
	changed="$changed -PAIRSRV_HOOK_TOKEN"
fi
[ -z "$changed" ] || echo ".env migrado:$changed"
