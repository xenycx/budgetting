// Package settings is the sealed key/value store over app_settings (setup
// wizard credentials) and the sealed per-user OAuth token storage.
//
// Every value is sealed with AES-256-GCM (internal/crypto). The AAD binds the
// ciphertext to its row ("app_settings:<key>", "oauth_tokens:<kind>:<user id>"),
// so sealed bytes cannot be swapped between keys, users or token kinds.
package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
)

// Store reads and writes sealed settings and OAuth tokens.
type Store struct {
	q      *dbq.Queries
	sealer *crypto.Sealer
	env    Env
}

// New builds a Store. db is a pool or a transaction; env holds the values that
// came from the environment (see EnvFromConfig) and win over stored ones.
func New(db dbq.DBTX, sealer *crypto.Sealer, env Env) *Store {
	return &Store{q: dbq.New(db), sealer: sealer, env: env}
}

// WithTx returns a Store bound to tx (same sealer and env).
func (s *Store) WithTx(tx pgx.Tx) *Store {
	return &Store{q: dbq.New(tx), sealer: s.sealer, env: s.env}
}

// String never reveals env secrets or key material.
func (s *Store) String() string { return "settings.Store{redacted}" }

// GoString never reveals env secrets or key material.
func (s *Store) GoString() string { return s.String() }

// LogValue never reveals env secrets or key material.
func (s *Store) LogValue() slog.Value { return slog.StringValue(s.String()) }

// KeyInfo describes a stored setting without its value.
type KeyInfo struct {
	Key       string    `json:"key"`
	UpdatedAt time.Time `json:"updated_at"`
}

func settingAAD(key string) []byte { return []byte("app_settings:" + key) }

// Get returns the plaintext of key; ok is false when it is not stored.
func (s *Store) Get(ctx context.Context, key string) (value string, ok bool, err error) {
	row, err := s.q.GetSetting(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("settings: get %s: %w", key, err)
	}
	pt, err := s.sealer.Open(row.ValueSealed, settingAAD(key))
	if err != nil {
		return "", false, fmt.Errorf("settings: open %s: %w", key, err)
	}
	return string(pt), true, nil
}

// Put seals and stores value under key (insert or replace).
func (s *Store) Put(ctx context.Context, key, value string) error {
	sealed, err := s.sealer.Seal([]byte(value), settingAAD(key))
	if err != nil {
		return fmt.Errorf("settings: seal %s: %w", key, err)
	}
	if err := s.q.PutSetting(ctx, dbq.PutSettingParams{Key: key, ValueSealed: sealed}); err != nil {
		return fmt.Errorf("settings: put %s: %w", key, err)
	}
	return nil
}

// Delete removes key; deleting a missing key is not an error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := s.q.DeleteSetting(ctx, key); err != nil {
		return fmt.Errorf("settings: delete %s: %w", key, err)
	}
	return nil
}

// Keys lists stored keys (never values), ordered by key.
func (s *Store) Keys(ctx context.Context) ([]KeyInfo, error) {
	rows, err := s.q.ListSettingKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list: %w", err)
	}
	out := make([]KeyInfo, len(rows))
	for i, r := range rows {
		out[i] = KeyInfo{Key: r.Key, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}
