package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Phone struct {
	ID      int64
	Name    string
	AddedBy string
	AddedAt int64
	LastAt  int64 // 0 = not yet
	IP      string
	Report  string // JSON
}

func (s *Store) AddPhone(ctx context.Context, name, secretHash, by string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO phones (name, secret_hash, added_by, added_at) VALUES (?, ?, ?, ?)`, name, secretHash, by, time.Now().Unix())
	return err
}

func (s *Store) Phones(ctx context.Context) ([]Phone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, added_by, added_at, last_at, ip, report FROM phones ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Phone{}
	for rows.Next() {
		var p Phone
		if err := rows.Scan(&p.ID, &p.Name, &p.AddedBy, &p.AddedAt, &p.LastAt, &p.IP, &p.Report); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PhoneReport saves what the phone with this secret says. ErrNotFound = there is none.
func (s *Store) PhoneReport(ctx context.Context, secretHash, ip, report string) (name string, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE phones SET last_at = ?, ip = ?, report = ? WHERE secret_hash = ?`, time.Now().Unix(), ip, report, secretHash)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	err = s.db.QueryRowContext(ctx, `SELECT name FROM phones WHERE secret_hash = ?`, secretHash).Scan(&name)
	return name, err
}

func (s *Store) DeletePhone(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM phones WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PhoneID is the phone with this secret. ErrNotFound = there is none.
func (s *Store) PhoneID(ctx context.Context, secretHash string) (id int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id FROM phones WHERE secret_hash = ?`, secretHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}
