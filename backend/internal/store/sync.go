package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SyncJob struct {
	ID                                             int64
	Name, SrcServer, SrcPath, DstServer, DstPath   string
	EveryMinutes                                   int64
	File                                           string // just this file in SrcPath; "" = the whole folder
	Once                                           bool   // a one-off copy: deleted once it has worked
	CreatedBy                                      string
	CreatedAt, StartedAt, FinishedAt, Files, Bytes int64
	Status, Message                                string
}

const syncCols = `id, name, src_server, src_path, dst_server, dst_path, every_minutes, created_by, created_at, started_at, finished_at, files, bytes, status, message, file, once`

func scanSync(row interface{ Scan(...any) error }) (*SyncJob, error) {
	j := &SyncJob{}
	err := row.Scan(&j.ID, &j.Name, &j.SrcServer, &j.SrcPath, &j.DstServer, &j.DstPath, &j.EveryMinutes, &j.CreatedBy,
		&j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.Files, &j.Bytes, &j.Status, &j.Message, &j.File, &j.Once)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) CreateSyncJob(ctx context.Context, j SyncJob) (*SyncJob, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO sync_jobs (name, src_server, src_path, dst_server, dst_path, every_minutes, created_by, created_at, file, once)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.Name, j.SrcServer, j.SrcPath, j.DstServer, j.DstPath, j.EveryMinutes, j.CreatedBy, time.Now().Unix(), j.File, j.Once)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.SyncJob(ctx, id)
}

func (s *Store) SyncJob(ctx context.Context, id int64) (*SyncJob, error) {
	return scanSync(s.db.QueryRowContext(ctx, `SELECT `+syncCols+` FROM sync_jobs WHERE id = ?`, id))
}

func (s *Store) ListSyncJobs(ctx context.Context) ([]*SyncJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+syncCols+` FROM sync_jobs ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*SyncJob
	for rows.Next() {
		j, err := scanSync(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) SetSyncSchedule(ctx context.Context, id, minutes int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sync_jobs SET every_minutes = ? WHERE id = ?`, minutes, id)
	return err
}

func (s *Store) DeleteSyncJob(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sync_jobs WHERE id = ?`, id)
	return err
}

func (s *Store) StartSyncRun(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sync_jobs SET status = 'running', started_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (s *Store) FinishSyncRun(ctx context.Context, id int64, status, message string, files, bytes int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sync_jobs SET status = ?, message = ?, files = ?, bytes = ?, finished_at = ? WHERE id = ?`,
		status, truncate(message, 1000), files, bytes, time.Now().Unix(), id)
	return err
}

// InterruptSyncRuns marks runs that were cut off when the hub last stopped.
func (s *Store) InterruptSyncRuns(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sync_jobs SET status = 'interrupted', message = 'The hub stopped during this run' WHERE status = 'running'`)
	return err
}
