-- Remote desktop: 1 = leave it running when nobody is connected.
ALTER TABLE servers ADD COLUMN desktop_keep INTEGER NOT NULL DEFAULT 0;
