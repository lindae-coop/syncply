-- Valores soltos do servidor (clave → JSON). Primeiro uso:
-- 'sftpgo_import', a marca e o informe da importación desde SFTPGo.
CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
