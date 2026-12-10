-- Phase 4: one-way folder copies between servers. Removing a server removes its jobs.
CREATE TABLE sync_jobs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT    NOT NULL,
    src_server    TEXT    NOT NULL REFERENCES servers(name) ON DELETE CASCADE,
    src_path      TEXT    NOT NULL,
    dst_server    TEXT    NOT NULL REFERENCES servers(name) ON DELETE CASCADE,
    dst_path      TEXT    NOT NULL,
    every_minutes INTEGER NOT NULL DEFAULT 0, -- 0 = only when asked
    created_by    TEXT    NOT NULL,
    created_at    INTEGER NOT NULL,
    started_at    INTEGER NOT NULL DEFAULT 0,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    status        TEXT    NOT NULL DEFAULT '', -- running, ok, partial, failed, stopped, interrupted
    message       TEXT    NOT NULL DEFAULT '',
    files         INTEGER NOT NULL DEFAULT 0,  -- copied in the last run
    bytes         INTEGER NOT NULL DEFAULT 0
);
