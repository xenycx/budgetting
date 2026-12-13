package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"budgetting/internal/config"
	"budgetting/internal/crypto"
	"budgetting/internal/db/dbq"
	"budgetting/internal/testdb"
)

func newStore(t *testing.T, env Env) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool, _ := testdb.New(t)
	sealer, err := crypto.NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return New(pool, sealer, env), pool
}

func TestPutGetDelete(t *testing.T) {
	s, pool := newStore(t, Env{})
	ctx := context.Background()

	if _, ok, err := s.Get(ctx, "missing"); ok || err != nil {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
	if err := s.Put(ctx, KeyAIAPIKey, "sk-ant-123"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, KeyAIAPIKey, "sk-ant-456"); err != nil { // upsert
		t.Fatal(err)
	}
	v, ok, err := s.Get(ctx, KeyAIAPIKey)
	if err != nil || !ok || v != "sk-ant-456" {
		t.Fatalf("get: %q %v %v", v, ok, err)
	}

	// Stored bytes are sealed, not plaintext.
	row, err := dbq.New(pool).GetSetting(ctx, KeyAIAPIKey)
	if err != nil || bytes.Contains(row.ValueSealed, []byte("sk-ant")) || row.ValueSealed[0] != crypto.Version1 {
		t.Fatalf("raw row: %v", err)
	}

	keys, err := s.Keys(ctx)
	if err != nil || len(keys) != 1 || keys[0].Key != KeyAIAPIKey {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	if err := s.Delete(ctx, KeyAIAPIKey); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, KeyAIAPIKey); err != nil { // idempotent
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(ctx, KeyAIAPIKey); ok {
		t.Fatal("still present")
	}
}

func TestSwappedRowFails(t *testing.T) {
	s, pool := newStore(t, Env{})
	ctx := context.Background()
	q := dbq.New(pool)
	if err := s.Put(ctx, KeyGoogleClientSecret, "secret"); err != nil {
		t.Fatal(err)
	}
	row, _ := q.GetSetting(ctx, KeyGoogleClientSecret)
	// Copy the sealed bytes to another key: must not decrypt there.
	if err := q.PutSetting(ctx, dbq.PutSettingParams{Key: KeyAIAPIKey, ValueSealed: row.ValueSealed}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, KeyAIAPIKey); !errors.Is(err, crypto.ErrDecrypt) {
		t.Fatalf("swapped value: %v", err)
	}
}

func TestEffectiveEnvWins(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t, Env{GoogleClientID: "env-id", AIAPIKey: "env-key"})
	must(t, s.SaveGoogle(ctx, GoogleCredentials{ClientID: "db-id", ClientSecret: NewSecret("db-secret")}))
	must(t, s.SaveAI(ctx, AICredentials{Provider: "fake", APIKey: NewSecret("db-key"), Model: "m1"}))

	e, err := s.Effective(ctx)
	must(t, err)
	check := func(name, got, want string, src, wantSrc Source) {
		t.Helper()
		if got != want || src != wantSrc {
			t.Fatalf("%s = %q/%q, want %q/%q", name, got, src, want, wantSrc)
		}
	}
	check("client_id", e.GoogleClientID.Value, "env-id", e.GoogleClientID.Source, SourceEnv)
	check("client_secret", e.GoogleClientSecret.Value.Reveal(), "db-secret", e.GoogleClientSecret.Source, SourceDB)
	check("ai_key", e.AIAPIKey.Value.Reveal(), "env-key", e.AIAPIKey.Source, SourceEnv)
	check("ai_provider", e.AIProvider.Value, "fake", e.AIProvider.Source, SourceDB)
	check("ai_model", e.AIModel.Value, "m1", e.AIModel.Source, SourceDB)
	if !e.GoogleConfigured() || !e.AIConfigured() {
		t.Fatal("configured flags")
	}
}

func TestSaveAIEmptyDeletes(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t, Env{})
	must(t, s.SaveAI(ctx, AICredentials{Provider: "anthropic", APIKey: NewSecret("k"), Model: "m"}))
	must(t, s.SaveAI(ctx, AICredentials{Provider: "fake"}))
	keys, err := s.Keys(ctx)
	must(t, err)
	if len(keys) != 1 || keys[0].Key != KeyAIProvider {
		t.Fatalf("keys after clearing: %+v", keys)
	}
}

func TestEffectiveEmpty(t *testing.T) {
	s, _ := newStore(t, Env{})
	e, err := s.Effective(context.Background())
	must(t, err)
	if e.GoogleConfigured() || e.AIConfigured() || e.GoogleClientID.Source != SourceNone || e.AIAPIKey.Set {
		t.Fatalf("empty: %+v", e)
	}
	if e.AIProvider.Value != DefaultAIProvider || e.AIProvider.Source != SourceNone {
		t.Fatalf("provider default: %+v", e.AIProvider)
	}
}

func TestEnvFromConfig(t *testing.T) {
	// Default provider without an env key is not "from env" (wizard may choose).
	if e := EnvFromConfig(&config.Config{AIProvider: "anthropic"}); e.AIProvider != "" {
		t.Fatalf("default provider counted as env: %+v", e)
	}
	if e := EnvFromConfig(&config.Config{AIProvider: "anthropic", AIAPIKey: "k"}); e.AIProvider != "anthropic" {
		t.Fatalf("provider with env key: %+v", e)
	}
	if e := EnvFromConfig(&config.Config{AIProvider: "fake"}); e.AIProvider != "fake" {
		t.Fatalf("explicit provider: %+v", e)
	}
	e := EnvFromConfig(&config.Config{GoogleClientID: "id", GoogleClientSecret: "sec", AIModel: "m"})
	if e.GoogleClientID != "id" || e.GoogleClientSecret != "sec" || e.AIModel != "m" {
		t.Fatalf("copy: %+v", e)
	}
}

func TestNoSecretsInOutput(t *testing.T) {
	const secret = "TOPSECRET-VALUE-42"
	exp := time.Now()
	e := Effective{
		GoogleClientID:     Value{Value: "id", Source: SourceEnv},
		GoogleClientSecret: secretOf(Value{Value: secret, Source: SourceDB}),
		AIAPIKey:           secretOf(Value{Value: secret, Source: SourceEnv}),
	}
	tok := OAuthToken{RefreshToken: NewSecret(secret), AccessToken: NewSecret(secret), Expiry: &exp}

	env := Env{GoogleClientSecret: secret, AIAPIKey: secret}
	sealer, _ := crypto.NewSealer(bytes.Repeat([]byte{7}, 32))
	store := New(nil, sealer, env)

	var outs []string
	for _, v := range []any{e, &e, tok, &tok, NewSecret(secret), e.AIAPIKey, env, &env, store} {
		for _, f := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			outs = append(outs, fmt.Sprintf(f, v))
		}
		j, err := json.Marshal(v)
		must(t, err)
		outs = append(outs, string(j))
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "v", v)
		slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "v", v)
		outs = append(outs, buf.String())
	}
	for _, o := range outs {
		if strings.Contains(o, secret) {
			t.Fatalf("secret leaked: %s", o)
		}
	}
	if j, _ := json.Marshal(e); !strings.Contains(string(j), `"google_client_secret":{"source":"db","set":true}`) {
		t.Fatalf("json shape: %s", j)
	}
}

func TestOAuthTokens(t *testing.T) {
	s, pool := newStore(t, Env{})
	ctx := context.Background()
	q := dbq.New(pool)
	u1 := createUser(t, q, "a@example.com")
	u2 := createUser(t, q, "b@example.com")

	if _, ok, err := s.GetOAuthToken(ctx, u1); ok || err != nil {
		t.Fatalf("none: %v %v", ok, err)
	}
	if err := s.PutOAuthToken(ctx, u1, OAuthToken{}); err == nil {
		t.Fatal("empty refresh token accepted")
	}

	// Without access token: stored as NULL.
	must(t, s.PutOAuthToken(ctx, u1, OAuthToken{RefreshToken: NewSecret("r1"), Scopes: "openid email"}))
	raw, err := q.GetOAuthToken(ctx, u1)
	must(t, err)
	if raw.AccessTokenSealed != nil || bytes.Contains(raw.RefreshTokenSealed, []byte("r1")) {
		t.Fatal("raw row: expected NULL access, sealed refresh")
	}
	tok, ok, err := s.GetOAuthToken(ctx, u1)
	must(t, err)
	if !ok || tok.RefreshToken.Reveal() != "r1" || tok.AccessToken.IsSet() || tok.Scopes != "openid email" {
		t.Fatalf("get: %+v", tok)
	}

	exp := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	must(t, s.UpdateOAuthAccessToken(ctx, u1, NewSecret("a1"), &exp))
	tok, _, err = s.GetOAuthToken(ctx, u1)
	must(t, err)
	if tok.AccessToken.Reveal() != "a1" || tok.Expiry == nil || !tok.Expiry.Equal(exp) {
		t.Fatalf("after update: %+v", tok)
	}
	if o := tok.OAuth2(); o.AccessToken != "a1" || o.RefreshToken != "r1" || !o.Expiry.Equal(exp) {
		t.Fatalf("oauth2: %+v", o)
	}

	// Swapping sealed tokens between users or between columns fails.
	must(t, q.PutOAuthToken(ctx, dbq.PutOAuthTokenParams{UserID: u2, RefreshTokenSealed: raw.RefreshTokenSealed}))
	if _, _, err := s.GetOAuthToken(ctx, u2); !errors.Is(err, crypto.ErrDecrypt) {
		t.Fatalf("cross-user swap: %v", err)
	}
	raw, _ = q.GetOAuthToken(ctx, u1)
	must(t, q.PutOAuthToken(ctx, dbq.PutOAuthTokenParams{UserID: u1, RefreshTokenSealed: raw.AccessTokenSealed}))
	if _, _, err := s.GetOAuthToken(ctx, u1); !errors.Is(err, crypto.ErrDecrypt) {
		t.Fatalf("column swap: %v", err)
	}

	must(t, s.DeleteOAuthToken(ctx, u1))
	if _, ok, _ := s.GetOAuthToken(ctx, u1); ok {
		t.Fatal("deleted token still present")
	}
}

func createUser(t *testing.T, q *dbq.Queries, email string) uuid.UUID {
	t.Helper()
	u, err := q.CreateUser(context.Background(), dbq.CreateUserParams{
		GoogleSub: "sub-" + email, Email: email, Role: "MEMBER", Locale: "ka",
	})
	must(t, err)
	return u.ID
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
