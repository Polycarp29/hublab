package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrTokenInvalid covers unknown, used and expired join tokens alike, so a
// caller can't tell them apart.
var ErrTokenInvalid = errors.New("join token is invalid, used or expired")

type JoinToken struct {
	ID        int64
	Name      string
	Tags      string
	Caps      string
	CreatedBy string
	CreatedAt int64
	ExpiresAt int64
	UsedAt    int64
}

func (s *Store) CreateJoinToken(ctx context.Context, tokenHash, name, tags, caps, by string, ttl time.Duration) (*JoinToken, error) {
	now := time.Now()
	t := &JoinToken{Name: name, Tags: tags, Caps: caps, CreatedBy: by, CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()}
	res, err := s.db.ExecContext(ctx, `INSERT INTO join_tokens (token_hash, name, tags, caps, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tokenHash, name, tags, caps, by, t.CreatedAt, t.ExpiresAt)
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

// RedeemJoinToken marks a live token used and returns it. One use only.
func (s *Store) RedeemJoinToken(ctx context.Context, tokenHash string) (*JoinToken, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t := &JoinToken{}
	err = tx.QueryRowContext(ctx, `SELECT id, name, tags, caps, created_by, created_at, expires_at FROM join_tokens
		WHERE token_hash = ? AND used_at = 0 AND expires_at > ?`, tokenHash, time.Now().Unix()).
		Scan(&t.ID, &t.Name, &t.Tags, &t.Caps, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	t.UsedAt = time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE join_tokens SET used_at = ? WHERE id = ?`, t.UsedAt, t.ID); err != nil {
		return nil, err
	}
	return t, tx.Commit()
}

// EnrollServer creates the server, or re-enrolls it with a new secret.
func (s *Store) EnrollServer(ctx context.Context, name, tags, caps, secretHash string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO servers (name, tags, caps, secret_hash, first_seen_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET tags = excluded.tags, caps = excluded.caps, secret_hash = excluded.secret_hash`,
		name, tags, caps, secretHash, now, now)
	return err
}

// ServerSecretHash returns "" for servers that predate enrollment.
func (s *Store) ServerSecretHash(ctx context.Context, name string) (string, error) {
	var h string
	err := s.db.QueryRowContext(ctx, `SELECT secret_hash FROM servers WHERE name = ?`, name).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return h, err
}

func (s *Store) DeleteServer(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM servers WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
