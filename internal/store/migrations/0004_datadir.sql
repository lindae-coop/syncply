-- v0.7.0: o disco dos recursos móntase en /srv/syncply/data (ata v0.6.x,
-- /srv/sftpgo/data, herdado de SFTPGo). Só cambia a ruta dentro dos
-- contedores: os ficheiros non se moven. A reconciliación pasa as rutas
-- novas ao Syncthing do servidor.
UPDATE resources
SET path = '/srv/syncply/data' || substr(path, length('/srv/sftpgo/data') + 1)
WHERE path = '/srv/sftpgo/data' OR path LIKE '/srv/sftpgo/data/%';

-- A marca e o informe da importación desde SFTPGo (v0.6.x) xa non se usan.
DELETE FROM settings WHERE key = 'sftpgo_import';
