package store

import (
	"context"
	"time"
)

// Alert is something that needs, or needed, someone's attention.
type Alert struct {
	ID                 int64
	Server, Kind, Text string
	StartedAt, EndedAt int64
}

func (s *Store) AddAlert(ctx context.Context, server, kind, text string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO alerts (server, kind, text, started_at) VALUES (?, ?, ?, ?)`, server, kind, truncate(text, 500), time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) EndAlert(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE alerts SET ended_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

// Alerts lists the newest first; with open, only those still going on.
func (s *Store) Alerts(ctx context.Context, open bool) ([]Alert, error) {
	where := ``
	if open {
		where = `WHERE ended_at = 0`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, server, kind, text, started_at, ended_at FROM alerts `+where+` ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Alert{}
	for rows.Next() {
		var a Alert
		if err := rows.Scan(&a.ID, &a.Server, &a.Kind, &a.Text, &a.StartedAt, &a.EndedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) PruneAlerts(ctx context.Context, age time.Duration) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM alerts WHERE ended_at > 0 AND ended_at < ?`, time.Now().Add(-age).Unix())
	return err
}
