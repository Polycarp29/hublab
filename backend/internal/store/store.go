// Package store is labhub's SQLite persistence: users, sessions, servers, audit.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, registers "sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

func Open(dataDir string) (*Store, error) {
	path := filepath.Join(dataDir, "labhub.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; keeps things simple and safe
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, time.Now().Unix()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---- users ----

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	Role         string `json:"role"`
	PasswordHash string `json:"-"`
	TOTPSecret   string `json:"-"`
	TOTPPending  string `json:"-"`
	CreatedAt    int64  `json:"created_at"`
	LastSeenAt   int64  `json:"last_seen_at"`
}

func (u *User) TOTPEnabled() bool { return u.TOTPSecret != "" }

const userCols = `id, username, password_hash, role, totp_secret, totp_pending, created_at, last_seen_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPSecret, &u.TOTPPending, &u.CreatedAt, &u.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (*User, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, created_at) VALUES (?, ?, ?, ?)`,
		username, passwordHash, role, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.UserByID(ctx, id)
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, username))
}

func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) SetPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	return err
}

func (s *Store) SetTOTPPending(ctx context.Context, id int64, secret string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET totp_pending = ? WHERE id = ?`, secret, id)
	return err
}

// EnableTOTP moves the pending secret into place.
func (s *Store) EnableTOTP(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET totp_secret = totp_pending, totp_pending = '' WHERE id = ? AND totp_pending != ''`, id)
	return err
}

func (s *Store) TouchUser(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

// ---- sessions ----

func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, ttl time.Duration, ip, ua string) error {
	now := time.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at, ip, user_agent) VALUES (?, ?, ?, ?, ?, ?)`,
		tokenHash, userID, now.Unix(), now.Add(ttl).Unix(), ip, truncate(ua, 300))
	return err
}

// SessionUser returns the user for a live session.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (*User, error) {
	cols := strings.ReplaceAll(userCols, ", ", ", u.")
	return scanUser(s.db.QueryRowContext(ctx,
		`SELECT u.`+cols+` FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, time.Now().Unix()))
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix())
	return err
}

// ---- servers ----

type ServerRow struct {
	Name        string
	Tags        string
	FirstSeenAt int64
	LastSeenAt  int64
	InfoJSON    string
	Caps        string
	DesktopKeep bool   // leave the remote desktop running when nobody is connected
	MAC         string // set by an owner; "" = use what the agent reports
}

// HasCap reports whether the server allows a capability such as "files".
func (r *ServerRow) HasCap(c string) bool {
	return slices.Contains(strings.Split(strings.ReplaceAll(r.Caps, " ", ""), ","), c)
}

func (s *Store) UpsertServer(ctx context.Context, name, infoJSON string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO servers (name, first_seen_at, last_seen_at, info_json) VALUES (?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET last_seen_at = excluded.last_seen_at, info_json = excluded.info_json`,
		name, now, now, infoJSON)
	return err
}

func (s *Store) ListServers(ctx context.Context) ([]ServerRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, tags, first_seen_at, last_seen_at, info_json, caps, mac, desktop_keep FROM servers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerRow
	for rows.Next() {
		var r ServerRow
		if err := rows.Scan(&r.Name, &r.Tags, &r.FirstSeenAt, &r.LastSeenAt, &r.InfoJSON, &r.Caps, &r.MAC, &r.DesktopKeep); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetServer(ctx context.Context, name string) (*ServerRow, error) {
	var r ServerRow
	err := s.db.QueryRowContext(ctx, `SELECT name, tags, first_seen_at, last_seen_at, info_json, caps, mac, desktop_keep FROM servers WHERE name = ?`, name).
		Scan(&r.Name, &r.Tags, &r.FirstSeenAt, &r.LastSeenAt, &r.InfoJSON, &r.Caps, &r.MAC, &r.DesktopKeep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &r, err
}

func (s *Store) SetServerMAC(ctx context.Context, name, mac string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE servers SET mac = ? WHERE name = ?`, mac, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetDesktopKeep(ctx context.Context, name string, keep bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET desktop_keep = ? WHERE name = ?`, keep, name)
	return err
}

// ---- audit ----

type Event struct {
	ID      int64  `json:"id"`
	At      int64  `json:"at"`
	User    string `json:"user"`
	Server  string `json:"server"`
	Event   string `json:"event"`
	Details string `json:"details"`
	IP      string `json:"ip"`
}

func (s *Store) AddAudit(ctx context.Context, e Event) error {
	if e.At == 0 {
		e.At = time.Now().Unix()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit (at, user, server, event, details, ip) VALUES (?, ?, ?, ?, ?, ?)`,
		e.At, e.User, e.Server, e.Event, truncate(e.Details, 1000), e.IP)
	return err
}

// PruneAudit forgets events older than age, and the oldest beyond most.
func (s *Store) PruneAudit(ctx context.Context, age time.Duration, most int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM audit WHERE at < ? OR id <= (SELECT COALESCE(MAX(id), 0) - ? FROM audit)`, time.Now().Add(-age).Unix(), most)
	return err
}

type AuditFilter struct {
	Limit  int
	Before int64 // id cursor: return events with id < Before
	User   string
	Server string
	Event  string
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]Event, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	q := `SELECT id, at, user, server, event, details, ip FROM audit WHERE 1=1`
	var args []any
	if f.Before > 0 {
		q += ` AND id < ?`
		args = append(args, f.Before)
	}
	if f.User != "" {
		q += ` AND user = ?`
		args = append(args, f.User)
	}
	if f.Server != "" {
		q += ` AND server = ?`
		args = append(args, f.Server)
	}
	if f.Event != "" {
		q += ` AND event = ?`
		args = append(args, f.Event)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.At, &e.User, &e.Server, &e.Event, &e.Details, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
