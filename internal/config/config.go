// Package config turns environment variables into a typed Config (PLAN.md §9).
// Secrets live only in the environment / .env; they are never logged.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

type Config struct {
	Env     string // "development" | "production" | "test"
	Addr    string // HTTP listen address, e.g. ":8080"
	BaseURL string // public URL, e.g. https://budget.example.ge

	EncryptionKey []byte // 32 bytes, AES-256-GCM key for app_settings / oauth tokens
	SessionSecret string

	DatabaseURL string

	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string
	// GoogleFake enables the offline fake identity/calendar provider
	// (GOOGLE_FAKE=1). Refused in production. For local demos and e2e tests.
	GoogleFake bool

	AIProvider string // "anthropic" (default) | "fake"
	AIAPIKey   string // optional; may be entered in the setup wizard instead
	AIModel    string

	NBGAPIURL string
	Location  *time.Location
	LogLevel  slog.Level
}

const DefaultNBGURL = "https://nbg.gov.ge/gw/api/ct/monetarypolicy/currencies/ka/json/"

// Load reads the process environment. Missing optional values get defaults;
// missing required values return an error naming the variables (never their values).
func Load() (*Config, error) {
	c := &Config{
		Env:                get("APP_ENV", "development"),
		Addr:               listenAddr(),
		BaseURL:            strings.TrimRight(get("APP_BASE_URL", "http://localhost:8080"), "/"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURL:  os.Getenv("GOOGLE_REDIRECT_URL"),
		AIProvider:         get("AI_PROVIDER", "anthropic"),
		AIAPIKey:           os.Getenv("AI_API_KEY"),
		AIModel:            os.Getenv("AI_MODEL"),
		NBGAPIURL:          get("NBG_API_URL", DefaultNBGURL),
		GoogleFake:         os.Getenv("GOOGLE_FAKE") == "1",
	}
	if c.GoogleRedirectURL == "" {
		c.GoogleRedirectURL = c.BaseURL + "/auth/google/callback"
	}

	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if c.SessionSecret == "" {
		missing = append(missing, "SESSION_SECRET")
	}
	rawKey := os.Getenv("APP_ENCRYPTION_KEY")
	if rawKey == "" {
		missing = append(missing, "APP_ENCRYPTION_KEY")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("config: missing required env: %s", strings.Join(missing, ", "))
	}

	key, err := base64.StdEncoding.DecodeString(rawKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("config: APP_ENCRYPTION_KEY must be 32 bytes, base64-encoded (openssl rand -base64 32)")
	}
	c.EncryptionKey = key
	if len(c.SessionSecret) < 32 {
		return nil, errors.New("config: SESSION_SECRET must be at least 32 characters")
	}

	if c.GoogleFake && c.IsProduction() {
		return nil, errors.New("config: GOOGLE_FAKE=1 is not allowed with APP_ENV=production")
	}

	tz := get("TZ", "Asia/Tbilisi")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("config: TZ %q: %w", tz, err)
	}
	c.Location = loc

	switch strings.ToLower(get("LOG_LEVEL", "info")) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		c.LogLevel = slog.LevelInfo
	}
	return c, nil
}

// IsProduction reports whether cookies must be Secure etc.
func (c *Config) IsProduction() bool { return c.Env == "production" }

// GoogleConfigured reports whether OAuth credentials came from the environment.
// (They may also be stored sealed in app_settings by the setup wizard.)
func (c *Config) GoogleConfigured() bool {
	return c.GoogleClientID != "" && c.GoogleClientSecret != ""
}

// LogValue keeps secrets out of logs if a Config is ever logged.
func (c *Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", c.Env),
		slog.String("addr", c.Addr),
		slog.String("base_url", c.BaseURL),
		slog.Bool("google_env", c.GoogleConfigured()),
		slog.String("ai_provider", c.AIProvider),
		slog.Bool("ai_key_env", c.AIAPIKey != ""),
	)
}

// listenAddr honours APP_ADDR, then PORT (set by PaaS hosts such as RivetPanel), then :8080.
func listenAddr() string {
	if v := os.Getenv("APP_ADDR"); v != "" {
		return v
	}
	if p := os.Getenv("PORT"); p != "" {
		return ":" + p
	}
	return ":8080"
}

func get(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
