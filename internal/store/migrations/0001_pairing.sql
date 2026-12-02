-- Estado da vinculación (antes state.json de pairsrv).

-- Usuarios con segredo do código de vinculación ou equipos. O nome é o da
-- conta (ata agora, o usuario de SFTPGo).
CREATE TABLE pairing_users (
	name             TEXT PRIMARY KEY,
	secret           TEXT NOT NULL DEFAULT '', -- base32; baleiro ata que se mostra o código
	last_otp_counter INTEGER NOT NULL DEFAULT 0,
	failures         INTEGER NOT NULL DEFAULT 0,
	locked_until     TEXT -- RFC 3339 (UTC); NULL se non está bloqueado
);

CREATE TABLE devices (
	id         TEXT PRIMARY KEY, -- Device ID de Syncthing
	user_name  TEXT NOT NULL REFERENCES pairing_users (name) ON DELETE CASCADE,
	pos        INTEGER NOT NULL, -- orde dentro do usuario
	name       TEXT NOT NULL,
	added_at   TEXT NOT NULL,    -- RFC 3339 (UTC)
	token_hash TEXT NOT NULL     -- sha256 do token do equipo
);
CREATE INDEX devices_user ON devices (user_name, pos);

-- Carpetas de Syncthing creadas por pairsrv (para borrar as que xa non se
-- ofrecen).
CREATE TABLE managed_folders (
	id TEXT PRIMARY KEY
);
