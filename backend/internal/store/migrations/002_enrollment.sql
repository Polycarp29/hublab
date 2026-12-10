-- Phase 2: per-server agent secrets, capabilities, one-time join tokens.
ALTER TABLE servers ADD COLUMN secret_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE servers ADD COLUMN caps TEXT NOT NULL DEFAULT 'shell,files,sync';

CREATE TABLE join_tokens (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash TEXT    NOT NULL UNIQUE,
    name       TEXT    NOT NULL,
    tags       TEXT    NOT NULL DEFAULT '',
    caps       TEXT    NOT NULL DEFAULT '',
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER NOT NULL DEFAULT 0
);
