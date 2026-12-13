package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"budgetting/internal/config"
)

// Setting keys written by the setup wizard.
const (
	KeyGoogleClientID     = "google.client_id"
	KeyGoogleClientSecret = "google.client_secret"
	KeyAIProvider         = "ai.provider"
	KeyAIAPIKey           = "ai.api_key"
	KeyAIModel            = "ai.model"
)

// DefaultAIProvider is used when neither env nor DB names a provider.
const DefaultAIProvider = "anthropic"

// Source says where an effective value came from.
type Source string

const (
	SourceNone Source = ""    // not configured (or the built-in AI provider default)
	SourceEnv  Source = "env" // environment / .env (wins)
	SourceDB   Source = "db"  // sealed in app_settings by the wizard
)

// Env holds credentials that came from the environment. Empty fields mean
// "not set in env". Printing or logging it never reveals the secrets.
type Env struct {
	GoogleClientID     string
	GoogleClientSecret string
	AIProvider         string
	AIAPIKey           string
	AIModel            string
}

// String implements fmt.Stringer without secrets.
func (e Env) String() string {
	return fmt.Sprintf("settings.Env{google_client_id:%q google_client_secret:%s ai_provider:%q ai_api_key:%s ai_model:%q}",
		e.GoogleClientID, NewSecret(e.GoogleClientSecret), e.AIProvider, NewSecret(e.AIAPIKey), e.AIModel)
}

// GoString implements fmt.GoStringer without secrets.
func (e Env) GoString() string { return e.String() }

// MarshalJSON encodes Env without secrets.
func (e Env) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"google_client_id":     e.GoogleClientID,
		"google_client_secret": NewSecret(e.GoogleClientSecret),
		"ai_provider":          e.AIProvider,
		"ai_api_key":           NewSecret(e.AIAPIKey),
		"ai_model":             e.AIModel,
	})
}

// LogValue implements slog.LogValuer without secrets.
func (e Env) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("google_client_id", e.GoogleClientID),
		slog.Bool("google_client_secret", e.GoogleClientSecret != ""),
		slog.String("ai_provider", e.AIProvider),
		slog.Bool("ai_api_key", e.AIAPIKey != ""),
		slog.String("ai_model", e.AIModel),
	)
}

// EnvFromConfig extracts the environment credentials from cfg.
//
// config.Load defaults AI_PROVIDER to "anthropic", so the provider is treated
// as coming from env only when it differs from that default or an env AI key
// is present; otherwise a provider chosen in the wizard may take effect.
func EnvFromConfig(cfg *config.Config) Env {
	e := Env{
		GoogleClientID:     cfg.GoogleClientID,
		GoogleClientSecret: cfg.GoogleClientSecret,
		AIAPIKey:           cfg.AIAPIKey,
		AIModel:            cfg.AIModel,
	}
	if cfg.AIProvider != "" && (cfg.AIProvider != DefaultAIProvider || cfg.AIAPIKey != "") {
		e.AIProvider = cfg.AIProvider
	}
	return e
}

// Value is a non-secret effective setting.
type Value struct {
	Value  string `json:"value"`
	Source Source `json:"source"`
}

// SecretValue is a secret effective setting; it never prints its value.
type SecretValue struct {
	Value  Secret `json:"-"`
	Source Source `json:"source"`
	Set    bool   `json:"set"`
}

// LogValue implements slog.LogValuer.
func (v SecretValue) LogValue() slog.Value {
	return slog.GroupValue(slog.Bool("set", v.Set), slog.String("source", string(v.Source)))
}

// Effective is the resolved configuration: env wins over DB per value.
// Printing, logging or JSON-encoding it never reveals secrets.
type Effective struct {
	GoogleClientID     Value       `json:"google_client_id"`
	GoogleClientSecret SecretValue `json:"google_client_secret"`
	AIProvider         Value       `json:"ai_provider"`
	AIAPIKey           SecretValue `json:"ai_api_key"`
	AIModel            Value       `json:"ai_model"`
}

// GoogleConfigured reports whether both OAuth client credentials are present.
func (e Effective) GoogleConfigured() bool {
	return e.GoogleClientID.Value != "" && e.GoogleClientSecret.Set
}

// AIConfigured reports whether an AI key is present (the "fake" provider needs none).
func (e Effective) AIConfigured() bool {
	return e.AIProvider.Value == "fake" || e.AIAPIKey.Set
}

// LogValue implements slog.LogValuer without secrets.
func (e Effective) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("google_client_id_source", string(e.GoogleClientID.Source)),
		slog.Any("google_client_secret", e.GoogleClientSecret),
		slog.String("ai_provider", e.AIProvider.Value),
		slog.Any("ai_api_key", e.AIAPIKey),
		slog.String("ai_model", e.AIModel.Value),
	)
}

// Effective resolves Google and AI credentials: env first, then DB.
func (s *Store) Effective(ctx context.Context) (Effective, error) {
	var e Effective
	var err error
	if e.GoogleClientID, err = s.resolve(ctx, s.env.GoogleClientID, KeyGoogleClientID); err != nil {
		return Effective{}, err
	}
	if e.AIProvider, err = s.resolve(ctx, s.env.AIProvider, KeyAIProvider); err != nil {
		return Effective{}, err
	}
	if e.AIProvider.Source == SourceNone {
		e.AIProvider = Value{Value: DefaultAIProvider, Source: SourceNone}
	}
	if e.AIModel, err = s.resolve(ctx, s.env.AIModel, KeyAIModel); err != nil {
		return Effective{}, err
	}
	sec, err := s.resolve(ctx, s.env.GoogleClientSecret, KeyGoogleClientSecret)
	if err != nil {
		return Effective{}, err
	}
	e.GoogleClientSecret = secretOf(sec)
	if sec, err = s.resolve(ctx, s.env.AIAPIKey, KeyAIAPIKey); err != nil {
		return Effective{}, err
	}
	e.AIAPIKey = secretOf(sec)
	return e, nil
}

func (s *Store) resolve(ctx context.Context, envVal, key string) (Value, error) {
	if envVal != "" {
		return Value{Value: envVal, Source: SourceEnv}, nil
	}
	v, ok, err := s.Get(ctx, key)
	if err != nil || !ok || v == "" {
		return Value{}, err
	}
	return Value{Value: v, Source: SourceDB}, nil
}

func secretOf(v Value) SecretValue {
	return SecretValue{Value: NewSecret(v.Value), Source: v.Source, Set: v.Value != ""}
}

// GoogleCredentials are what the setup wizard stores for OAuth.
type GoogleCredentials struct {
	ClientID     string
	ClientSecret Secret
}

// AICredentials are what the setup wizard stores for the AI provider.
type AICredentials struct {
	Provider string
	APIKey   Secret
	Model    string
}

// SaveGoogle stores the OAuth client credentials (both sealed). Use WithTx
// for atomicity.
func (s *Store) SaveGoogle(ctx context.Context, c GoogleCredentials) error {
	if err := s.Put(ctx, KeyGoogleClientID, c.ClientID); err != nil {
		return err
	}
	return s.Put(ctx, KeyGoogleClientSecret, c.ClientSecret.Reveal())
}

// SaveAI stores the AI provider settings. An empty APIKey or Model deletes
// the stored value (empty strings are never sealed). Use WithTx for atomicity.
func (s *Store) SaveAI(ctx context.Context, c AICredentials) error {
	if err := s.putOrDelete(ctx, KeyAIProvider, c.Provider); err != nil {
		return err
	}
	if err := s.putOrDelete(ctx, KeyAIAPIKey, c.APIKey.Reveal()); err != nil {
		return err
	}
	return s.putOrDelete(ctx, KeyAIModel, c.Model)
}

func (s *Store) putOrDelete(ctx context.Context, key, value string) error {
	if value == "" {
		return s.Delete(ctx, key)
	}
	return s.Put(ctx, key, value)
}
