package config

import (
	"strings"
	"testing"
)

func TestLoadMissing(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("APP_ENCRYPTION_KEY", "")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("want missing error, got %v", err)
	}
}

func TestLoadOK(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("APP_ENCRYPTION_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("APP_BASE_URL", "https://b.example/")
	t.Setenv("GOOGLE_REDIRECT_URL", "")
	t.Setenv("TZ", "Asia/Tbilisi")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.EncryptionKey) != 32 || c.GoogleRedirectURL != "https://b.example/auth/google/callback" {
		t.Fatalf("bad config %+v", c)
	}
}

func TestBadKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("APP_ENCRYPTION_KEY", "c2hvcnQ=")
	if _, err := Load(); err == nil {
		t.Fatal("short key should fail")
	}
}
