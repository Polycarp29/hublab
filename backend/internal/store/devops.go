package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ---- jobs and their runs ----

type Job struct {
	ID                                             int64
	Kind, Name, Servers, Spec, Schedule, CreatedBy string
	CreatedAt, StartedAt                           int64
	Env                                            []byte // encrypted
}

type Run struct {
	ID, JobID                                                 int64
	Server, By, Status, Summary, Output, CommitFrom, CommitTo string
	StartedAt, FinishedAt                                     int64
}

const jobCols = `id, kind, name, servers, spec, schedule, created_by, created_at, started_at, env`

func scanJob(row interface{ Scan(...any) error }) (*Job, error) {
	j := &Job{}
	err := row.Scan(&j.ID, &j.Kind, &j.Name, &j.Servers, &j.Spec, &j.Schedule, &j.CreatedBy, &j.CreatedAt, &j.StartedAt, &j.Env)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) CreateJob(ctx context.Context, j Job) (*Job, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO jobs (kind, name, servers, spec, schedule, created_by, created_at, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		j.Kind, j.Name, j.Servers, j.Spec, j.Schedule, j.CreatedBy, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.Job(ctx, id)
}

func (s *Store) UpdateJob(ctx context.Context, j Job) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET name = ?, servers = ?, spec = ?, schedule = ? WHERE id = ?`, j.Name, j.Servers, j.Spec, j.Schedule, j.ID)
	return err
}

func (s *Store) Job(ctx context.Context, id int64) (*Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobCols+` FROM jobs WHERE id = ?`, id))
}

// Jobs lists one kind, or all with "".
func (s *Store) Jobs(ctx context.Context, kind string) ([]*Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobCols+` FROM jobs WHERE ? = '' OR kind = ? ORDER BY name, id`, kind, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) SetJobEnv(ctx context.Context, id int64, env []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET env = ? WHERE id = ?`, env, id)
	return err
}

func (s *Store) DeleteJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id)
	return err
}

func (s *Store) JobStarted(ctx context.Context, id int64, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET started_at = ? WHERE id = ?`, at.Unix(), id)
	return err
}

const runCols = `id, job_id, server, by, status, summary, commit_from, commit_to, started_at, finished_at`

func (s *Store) AddRun(ctx context.Context, r Run) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO runs (job_id, server, by, status, started_at) VALUES (?, ?, ?, 'running', ?)`, r.JobID, r.Server, r.By, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) FinishRun(ctx context.Context, r Run) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, summary = ?, output = ?, commit_from = ?, commit_to = ?, finished_at = ? WHERE id = ?`,
		r.Status, truncate(r.Summary, 500), r.Output, r.CommitFrom, r.CommitTo, time.Now().Unix(), r.ID)
	if err == nil { // keep the last 50 of each job on each server
		_, err = s.db.ExecContext(ctx, `DELETE FROM runs WHERE job_id = ? AND server = ? AND id NOT IN (SELECT id FROM runs WHERE job_id = ? AND server = ? ORDER BY id DESC LIMIT 50)`,
			r.JobID, r.Server, r.JobID, r.Server)
	}
	return err
}

func (s *Store) DeleteRun(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE id = ?`, id)
	return err
}

// InterruptRuns marks runs that were going on when the hub last stopped.
func (s *Store) InterruptRuns(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status = 'interrupted', summary = 'The hub stopped during this; it may have gone on', finished_at = ? WHERE status = 'running'`, time.Now().Unix())
	return err
}

func scanRun(row interface{ Scan(...any) error }, more ...any) (Run, error) {
	var r Run
	err := row.Scan(append([]any{&r.ID, &r.JobID, &r.Server, &r.By, &r.Status, &r.Summary, &r.CommitFrom, &r.CommitTo, &r.StartedAt, &r.FinishedAt}, more...)...)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

func (s *Store) Run(ctx context.Context, id int64) (Run, error) {
	var out string
	r, err := scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+`, output FROM runs WHERE id = ?`, id), &out)
	r.Output = out
	return r, err
}

func (s *Store) queryRuns(ctx context.Context, q string, args ...any) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Runs lists a job's, newest first, without their output.
func (s *Store) Runs(ctx context.Context, job int64) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs WHERE job_id = ? ORDER BY id DESC LIMIT 100`, job)
}

// LastRuns lists the newest run of every job on every server.
func (s *Store) LastRuns(ctx context.Context) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs WHERE id IN (SELECT MAX(id) FROM runs GROUP BY job_id, server)`)
}

// ---- uptime ----

type Check struct {
	ID                               int64
	Name, Target, Keyword, CreatedBy string
	Insecure, Paused                 bool
	Every, CreatedAt                 int64
}

func (s *Store) SaveCheck(ctx context.Context, c Check) (int64, error) {
	if c.ID != 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE checks SET name = ?, target = ?, keyword = ?, insecure = ?, every = ?, paused = ? WHERE id = ?`, c.Name, c.Target, c.Keyword, c.Insecure, c.Every, c.Paused, c.ID)
		return c.ID, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO checks (name, target, keyword, insecure, every, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.Name, c.Target, c.Keyword, c.Insecure, c.Every, c.CreatedBy, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteCheck(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM checks WHERE id = ?`, id)
	return err
}

func (s *Store) Checks(ctx context.Context) ([]Check, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, target, keyword, insecure, every, paused, created_by, created_at FROM checks ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Check{}
	for rows.Next() {
		var c Check
		if err := rows.Scan(&c.ID, &c.Name, &c.Target, &c.Keyword, &c.Insecure, &c.Every, &c.Paused, &c.CreatedBy, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) AddCheckResult(ctx context.Context, check int64, at time.Time, ok bool, took time.Duration) error {
	good, bad, ms := 0, 1, int64(0)
	if ok {
		good, bad, ms = 1, 0, took.Milliseconds()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO check_history (check_id, t, good, bad, ms) SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM checks WHERE id = ?)
		ON CONFLICT(check_id, t) DO UPDATE SET good = good + excluded.good, bad = bad + excluded.bad, ms = ms + excluded.ms`,
		check, at.Unix()/300*300, good, bad, ms, check)
	return err
}

type CheckPoint struct{ T, Good, Bad, MS int64 }

// CheckHistory adds results up over step seconds.
func (s *Store) CheckHistory(ctx context.Context, check int64, since time.Time, step int64) ([]CheckPoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t / ? * ? AS b, SUM(good), SUM(bad), SUM(ms) FROM check_history WHERE check_id = ? AND t >= ? GROUP BY b ORDER BY b`, step, step, check, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CheckPoint{}
	for rows.Next() {
		var p CheckPoint
		if err := rows.Scan(&p.T, &p.Good, &p.Bad, &p.MS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---- metrics ----

type Metric struct {
	T                      int64
	CPU, Mem, Disk, Rx, Tx float64
}

func (s *Store) AddMetric(ctx context.Context, server string, m Metric) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO metrics (server, t, cpu, mem, disk, rx, tx) SELECT ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM servers WHERE name = ?)
		ON CONFLICT(server, t) DO NOTHING`, server, m.T, m.CPU, m.Mem, m.Disk, m.Rx, m.Tx, server)
	return err
}

// MetricHistory averages over step seconds.
func (s *Store) MetricHistory(ctx context.Context, server string, since time.Time, step int64) ([]Metric, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t / ? * ? AS b, AVG(cpu), AVG(mem), MAX(disk), AVG(rx), AVG(tx) FROM metrics WHERE server = ? AND t >= ? GROUP BY b ORDER BY b`, step, step, server, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Metric{}
	for rows.Next() {
		var m Metric
		if err := rows.Scan(&m.T, &m.CPU, &m.Mem, &m.Disk, &m.Rx, &m.Tx); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PruneHistory forgets measurements older than age, and those of servers that are gone.
func (s *Store) PruneHistory(ctx context.Context, age time.Duration) error {
	old := time.Now().Add(-age).Unix()
	_, err := s.db.ExecContext(ctx, `DELETE FROM metrics WHERE t < ? OR server NOT IN (SELECT name FROM servers)`, old)
	_, err2 := s.db.ExecContext(ctx, `DELETE FROM check_history WHERE t < ?`, old)
	return errors.Join(err, err2)
}
