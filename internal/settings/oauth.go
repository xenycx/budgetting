package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"budgetting/internal/db/dbq"
)

// OAuthToken is a user's Google token pair, decrypted. Printing, logging or
// JSON-encoding it never reveals the tokens.
type OAuthToken struct {
	RefreshToken Secret
	AccessToken  Secret     // may be empty
	Scopes       string     // space-separated
	Expiry       *time.Time // access token expiry; nil if unknown
}

// LogValue implements slog.LogValuer without the tokens.
func (t OAuthToken) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Bool("refresh", t.RefreshToken.IsSet()),
		slog.Bool("access", t.AccessToken.IsSet()),
		slog.String("scopes", t.Scopes),
	)
}

// OAuth2 converts to an *oauth2.Token for use with an oauth2.Config.
func (t OAuthToken) OAuth2() *oauth2.Token {
	tok := &oauth2.Token{
		RefreshToken: t.RefreshToken.Reveal(),
		AccessToken:  t.AccessToken.Reveal(),
		TokenType:    "Bearer",
	}
	if t.Expiry != nil {
		tok.Expiry = *t.Expiry
	}
	return tok
}

func refreshAAD(u uuid.UUID) []byte { return []byte("oauth_tokens:refresh:" + u.String()) }
func accessAAD(u uuid.UUID) []byte  { return []byte("oauth_tokens:access:" + u.String()) }

// PutOAuthToken seals and stores (insert or replace) a user's tokens. An empty
// AccessToken is stored as NULL.
func (s *Store) PutOAuthToken(ctx context.Context, userID uuid.UUID, t OAuthToken) error {
	if !t.RefreshToken.IsSet() {
		return errors.New("settings: refresh token required")
	}
	rt, err := s.sealer.Seal([]byte(t.RefreshToken.Reveal()), refreshAAD(userID))
	if err != nil {
		return fmt.Errorf("settings: seal refresh token: %w", err)
	}
	at, err := s.sealAccess(userID, t.AccessToken)
	if err != nil {
		return err
	}
	err = s.q.PutOAuthToken(ctx, dbq.PutOAuthTokenParams{
		UserID: userID, RefreshTokenSealed: rt, AccessTokenSealed: at, Scopes: t.Scopes, Expiry: t.Expiry,
	})
	if err != nil {
		return fmt.Errorf("settings: put oauth token: %w", err)
	}
	return nil
}

// UpdateOAuthAccessToken replaces only the access token and its expiry (after
// a refresh). It is a no-op when the user has no stored token.
func (s *Store) UpdateOAuthAccessToken(ctx context.Context, userID uuid.UUID, access Secret, expiry *time.Time) error {
	at, err := s.sealAccess(userID, access)
	if err != nil {
		return err
	}
	err = s.q.UpdateOAuthAccessToken(ctx, dbq.UpdateOAuthAccessTokenParams{UserID: userID, AccessTokenSealed: at, Expiry: expiry})
	if err != nil {
		return fmt.Errorf("settings: update access token: %w", err)
	}
	return nil
}

// GetOAuthToken returns the user's decrypted tokens; ok is false when none are stored.
func (s *Store) GetOAuthToken(ctx context.Context, userID uuid.UUID) (tok OAuthToken, ok bool, err error) {
	row, err := s.q.GetOAuthToken(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthToken{}, false, nil
	}
	if err != nil {
		return OAuthToken{}, false, fmt.Errorf("settings: get oauth token: %w", err)
	}
	rt, err := s.sealer.Open(row.RefreshTokenSealed, refreshAAD(userID))
	if err != nil {
		return OAuthToken{}, false, fmt.Errorf("settings: open refresh token: %w", err)
	}
	tok = OAuthToken{RefreshToken: NewSecret(string(rt)), Scopes: row.Scopes, Expiry: row.Expiry}
	if row.AccessTokenSealed != nil {
		at, err := s.sealer.Open(row.AccessTokenSealed, accessAAD(userID))
		if err != nil {
			return OAuthToken{}, false, fmt.Errorf("settings: open access token: %w", err)
		}
		tok.AccessToken = NewSecret(string(at))
	}
	return tok, true, nil
}

// DeleteOAuthToken removes the user's tokens (e.g. on revoke).
func (s *Store) DeleteOAuthToken(ctx context.Context, userID uuid.UUID) error {
	if err := s.q.DeleteOAuthToken(ctx, userID); err != nil {
		return fmt.Errorf("settings: delete oauth token: %w", err)
	}
	return nil
}

func (s *Store) sealAccess(userID uuid.UUID, access Secret) ([]byte, error) {
	if !access.IsSet() {
		return nil, nil
	}
	at, err := s.sealer.Seal([]byte(access.Reveal()), accessAAD(userID))
	if err != nil {
		return nil, fmt.Errorf("settings: seal access token: %w", err)
	}
	return at, nil
}
