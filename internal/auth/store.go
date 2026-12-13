package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"budgetting/internal/core"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
)

const (
	// IdleTimeout is how long a session lives without activity.
	IdleTimeout = 30 * 24 * time.Hour
	// TouchInterval is the minimum gap between two sliding-expiry updates.
	TouchInterval = 5 * time.Minute

	tokenBytes   = 32
	maxTokenLen  = 128
	maxUserAgent = 256
)

// ErrNoSession means the token is unknown or expired.
var ErrNoSession = errors.New("auth: no such session")

// Store persists sessions. The DB only ever sees hex(sha256(token)).
type Store struct {
	q     *dbq.Queries
	clock core.Clock
	idle  time.Duration
	touch time.Duration
}

// NewStore builds a session store over db (pool or transaction).
func NewStore(db dbq.DBTX) *Store {
	return &Store{q: dbq.New(db), clock: core.SystemClock{}, idle: IdleTimeout, touch: TouchInterval}
}

// Create starts a session and returns the raw token (cookie value) and its
// CSRF token.
func (s *Store) Create(ctx context.Context, userID uuid.UUID, userAgent string) (token, csrf string, err error) {
	token, csrf = crypto.RandomToken(tokenBytes), crypto.RandomToken(tokenBytes)
	_, err = s.q.CreateSession(ctx, dbq.CreateSessionParams{
		ID:        crypto.HashToken(token),
		UserID:    userID,
		Csrf:      csrf,
		UserAgent: clipUA(userAgent),
		ExpiresAt: s.clock.Now().Add(s.idle),
	})
	if err != nil {
		return "", "", fmt.Errorf("auth: create session: %w", err)
	}
	return token, csrf, nil
}

// Lookup resolves a raw token to its principal. When the session was last
// seen more than TouchInterval ago its expiry slides forward and touched is
// true (callers refresh the cookies).
func (s *Store) Lookup(ctx context.Context, token string) (p *Principal, touched bool, err error) {
	if token == "" || len(token) > maxTokenLen {
		return nil, false, ErrNoSession
	}
	row, err := s.q.GetSessionWithUser(ctx, crypto.HashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, ErrNoSession
	}
	if err != nil {
		return nil, false, fmt.Errorf("auth: lookup session: %w", err)
	}
	now := s.clock.Now()
	if now.Sub(row.Session.LastSeenAt) >= s.touch {
		err := s.q.TouchSession(ctx, dbq.TouchSessionParams{ID: row.Session.ID, ExpiresAt: now.Add(s.idle)})
		if err != nil {
			return nil, false, fmt.Errorf("auth: touch session: %w", err)
		}
		touched = true
	}
	return newPrincipal(row.User, row.Session), touched, nil
}

// Delete ends the session identified by its raw token.
func (s *Store) Delete(ctx context.Context, token string) error {
	return s.deleteID(ctx, crypto.HashToken(token))
}

func (s *Store) deleteID(ctx context.Context, id string) error {
	if err := s.q.DeleteSession(ctx, id); err != nil {
		return fmt.Errorf("auth: delete session: %w", err)
	}
	return nil
}

// DeleteUser ends every session of a user (member removed, role changed).
func (s *Store) DeleteUser(ctx context.Context, userID uuid.UUID) error {
	if err := s.q.DeleteUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("auth: delete user sessions: %w", err)
	}
	return nil
}

// DeleteExpired removes expired sessions and returns how many were removed.
func (s *Store) DeleteExpired(ctx context.Context) (int64, error) {
	n, err := s.q.DeleteExpiredSessions(ctx)
	if err != nil {
		return 0, fmt.Errorf("auth: delete expired sessions: %w", err)
	}
	return n, nil
}

func clipUA(ua string) string {
	if len(ua) > maxUserAgent {
		ua = ua[:maxUserAgent]
	}
	return strings.ToValidUTF8(ua, "")
}
