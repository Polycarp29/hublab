CREATE TABLE alerts (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    server     TEXT    NOT NULL DEFAULT '',
    kind       TEXT    NOT NULL,
    text       TEXT    NOT NULL,
    started_at INTEGER NOT NULL,
    ended_at   INTEGER NOT NULL DEFAULT 0 -- 0 = still so
);
