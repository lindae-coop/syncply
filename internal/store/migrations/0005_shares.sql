-- Ligazóns públicas (paso 8): un ficheiro ou unha carpeta dun recurso, para
-- quen teña a ligazón, ata unha data. Do token só se garda o SHA-256 (o
-- token mostrase unha vez, ao crear). Datas en ms desde 1970 (UTC).
CREATE TABLE shares (
	id            INTEGER PRIMARY KEY,
	token_hash    TEXT NOT NULL UNIQUE,
	resource_id   INTEGER NOT NULL REFERENCES resources (id) ON DELETE CASCADE,
	path          TEXT NOT NULL,                 -- relativa no recurso ('' = raíz)
	kind          TEXT NOT NULL CHECK (kind IN ('file', 'dir')),
	created_by    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	created_at    INTEGER NOT NULL,
	expires_at    INTEGER NOT NULL,
	password_hash TEXT NOT NULL DEFAULT '',      -- '' = sen contrasinal
	max_downloads INTEGER,                       -- NULL = sen límite
	downloads     INTEGER NOT NULL DEFAULT 0,
	last_access   INTEGER,
	revoked_at    INTEGER
);
CREATE INDEX shares_created_by ON shares (created_by);
CREATE INDEX shares_expires_at ON shares (expires_at);
