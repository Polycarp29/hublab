-- Android phones that report how they are.
CREATE TABLE phones (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE,
  secret_hash TEXT NOT NULL UNIQUE,
  added_by TEXT NOT NULL,
  added_at INTEGER NOT NULL,
  last_at INTEGER NOT NULL DEFAULT 0,
  ip TEXT NOT NULL DEFAULT '',
  report TEXT NOT NULL DEFAULT '{}'
);
