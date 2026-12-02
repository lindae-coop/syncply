-- Contas, grupos e recursos (antes en SFTPGo). Datas en ms desde 1970 (UTC).

CREATE TABLE users (
	id            INTEGER PRIMARY KEY,
	name          TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL DEFAULT '', -- PHC (argon2id) ou bcrypt importado; '' = non pode entrar
	disabled      INTEGER NOT NULL DEFAULT 0,
	expires_at    INTEGER,                  -- NULL = sen caducidade
	web_allowed   INTEGER NOT NULL DEFAULT 1, -- 0: sen web nin sincronización (importados de SFTPGo sen WebClient)
	description   TEXT NOT NULL DEFAULT '',
	created_at    INTEGER NOT NULL,
	last_login    INTEGER
);

CREATE TABLE admins (
	id            INTEGER PRIMARY KEY,
	name          TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	created_at    INTEGER NOT NULL,
	last_login    INTEGER
);

CREATE TABLE groups (
	id          INTEGER PRIMARY KEY,
	name        TEXT NOT NULL UNIQUE,
	description TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);

CREATE TABLE group_members (
	group_id INTEGER NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
	user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
	PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);

-- Un recurso é un directorio do disco que se pode ofrecer en Syncthing e,
-- máis adiante, ver na web. kind 'home': directorio persoal dun usuario.
CREATE TABLE resources (
	id           INTEGER PRIMARY KEY,
	kind         TEXT NOT NULL CHECK (kind IN ('home', 'shared')),
	name         TEXT NOT NULL,
	path         TEXT NOT NULL UNIQUE,
	syncthing_id TEXT NOT NULL UNIQUE, -- estable: os importados conservan o de SFTPGo
	description  TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	UNIQUE (kind, name)
);

-- Quen pode usar cada recurso. Só se ofrecen en Syncthing os de 'write'.
CREATE TABLE grants (
	resource_id  INTEGER NOT NULL REFERENCES resources (id) ON DELETE CASCADE,
	subject_type TEXT NOT NULL CHECK (subject_type IN ('user', 'group')),
	subject_id   INTEGER NOT NULL,
	perm         TEXT NOT NULL CHECK (perm IN ('read', 'write')),
	PRIMARY KEY (resource_id, subject_type, subject_id)
);
CREATE INDEX grants_subject ON grants (subject_type, subject_id);

-- subject_id non pode ter clave foránea (apunta a dúas táboas).
CREATE TRIGGER users_delete_grants AFTER DELETE ON users BEGIN
	DELETE FROM grants WHERE subject_type = 'user' AND subject_id = OLD.id;
END;
CREATE TRIGGER groups_delete_grants AFTER DELETE ON groups BEGIN
	DELETE FROM grants WHERE subject_type = 'group' AND subject_id = OLD.id;
END;
