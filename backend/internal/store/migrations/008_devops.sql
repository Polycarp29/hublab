-- Scripts to run on servers, and projects to deploy.
CREATE TABLE jobs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT    NOT NULL, -- script, deploy
    name       TEXT    NOT NULL,
    servers    TEXT    NOT NULL, -- comma separated
    spec       TEXT    NOT NULL, -- JSON, by kind
    schedule   TEXT    NOT NULL DEFAULT '',
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    started_at INTEGER NOT NULL DEFAULT 0 -- last begun by its schedule
);
CREATE TABLE runs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id      INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    server      TEXT    NOT NULL,
    by          TEXT    NOT NULL DEFAULT '', -- '' = its schedule
    status      TEXT    NOT NULL,            -- running, ok, failed, stopped, interrupted
    summary     TEXT    NOT NULL DEFAULT '',
    output      TEXT    NOT NULL DEFAULT '',
    commit_from TEXT    NOT NULL DEFAULT '',
    commit_to   TEXT    NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX runs_job ON runs(job_id, id);

-- Websites and ports to keep an eye on.
CREATE TABLE checks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT    NOT NULL,
    target     TEXT    NOT NULL, -- http(s)://... or host:port
    keyword    TEXT    NOT NULL DEFAULT '',
    insecure   INTEGER NOT NULL DEFAULT 0, -- don't mind an untrusted certificate
    every      INTEGER NOT NULL,           -- seconds
    paused     INTEGER NOT NULL DEFAULT 0,
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE TABLE check_history (
    check_id INTEGER NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    t        INTEGER NOT NULL, -- start of five minutes
    good     INTEGER NOT NULL,
    bad      INTEGER NOT NULL,
    ms       INTEGER NOT NULL, -- sum over the good ones
    PRIMARY KEY (check_id, t)
) WITHOUT ROWID;

-- Five-minute averages.
CREATE TABLE metrics (
    server TEXT    NOT NULL,
    t      INTEGER NOT NULL,
    cpu    REAL    NOT NULL,
    mem    REAL    NOT NULL,
    disk   REAL    NOT NULL, -- fullest
    rx     REAL    NOT NULL,
    tx     REAL    NOT NULL,
    PRIMARY KEY (server, t)
) WITHOUT ROWID;
