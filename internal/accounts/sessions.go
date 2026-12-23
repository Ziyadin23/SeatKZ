package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SessionLifetime is how long a login lasts.
const SessionLifetime = 30 * 24 * time.Hour

// ErrNoSession means the token belongs to no session, or to one that has expired.
var ErrNoSession = errors.New("no such session")

const tokenSize = 32

// CreateSession logs the user in and returns the token for the cookie. The token is
// 32 random bytes; the database keeps only its hash, so reading the database
// doesn't let anyone use somebody's session.
func (s *Service) CreateSession(ctx context.Context, userID uuid.UUID) (string, error) {
	token := make([]byte, tokenSize)
	rand.Read(token) // never fails
	hash := sha256.Sum256(token)

	// Expired sessions are cleared out here, so the table needs no cleaning job.
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
		return "", err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, now() + $3::interval)`, hash[:], userID, SessionLifetime)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(token), nil
}

// UserBySession returns who the token belongs to.
func (s *Service) UserBySession(ctx context.Context, token string) (User, error) {
	hash, ok := tokenHash(token)
	if !ok {
		return User{}, ErrNoSession
	}
	u, err := scanUser(s.pool.QueryRow(ctx, `
		SELECT u.id, u.telegram_id, coalesce(u.telegram_username, ''), u.name
		  FROM sessions s
		  JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > now()`, hash))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoSession
	}
	return u, err
}

// DeleteSession logs out. Unknown tokens are ignored.
func (s *Service) DeleteSession(ctx context.Context, token string) error {
	hash, ok := tokenHash(token)
	if !ok {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

func tokenHash(token string) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != tokenSize {
		return nil, false
	}
	hash := sha256.Sum256(raw)
	return hash[:], true
}
