package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// ErrRefreshRefused covers unknown, expired and closed-attempt credentials.
var ErrRefreshRefused = errors.New("job credential renewal refused")

const refreshLifetime = 7 * 24 * time.Hour

// IssueRefresh keeps only a hash. Relaunching the same attempt must not revoke
// credentials held by a container which the runtime may reuse.
func (s *Store) IssueRefresh(ctx context.Context, executionID string, at time.Time) (string, error) {
	if executionID == "" {
		return "", ErrRefreshRefused
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	hash := sha256.Sum256([]byte(token))
	err := s.database.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+s.progress+" (job_run) VALUES (?) ON CONFLICT DO NOTHING", executionID); err != nil {
			return err
		}
		var closed bool
		if err := tx.QueryRowContext(ctx, "SELECT log_closed FROM "+s.progress+" WHERE job_run = ?", executionID).Scan(&closed); err != nil {
			return err
		}
		if closed {
			return ErrRefreshRefused
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+s.refresh+" WHERE job_run = ? AND expires_at <= ?", executionID, formatTime(at)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+s.refresh+" (token_hash, job_run, expires_at) VALUES (?, ?, ?)", hash[:], executionID, formatTime(at.Add(refreshLifetime)))
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// RenewRefresh atomically verifies the attempt and extends an active credential.
func (s *Store) RenewRefresh(ctx context.Context, executionID, token string, at time.Time) error {
	if len(token) != 43 {
		return ErrRefreshRefused
	}
	hash := sha256.Sum256([]byte(token))
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE "+s.refresh+" SET expires_at = ? WHERE token_hash = ? AND job_run = ? AND expires_at > ? AND EXISTS (SELECT 1 FROM "+s.progress+" WHERE job_run = ? AND log_closed = 0)", formatTime(at.Add(refreshLifetime)), hash[:], executionID, formatTime(at), executionID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrRefreshRefused
		}
		return nil
	})
}
