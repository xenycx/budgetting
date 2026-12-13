package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureSecretsFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	t.Setenv("APP_SECRETS_DIR", dir)
	t.Setenv("APP_ENCRYPTION_KEY", "")
	t.Setenv("SESSION_SECRET", "")
	t.Setenv("PGPASSWORD", "")
	if err := EnsureSecretsFile(); err != nil {
		t.Fatal(err)
	}
	key, sess, pg := os.Getenv("APP_ENCRYPTION_KEY"), os.Getenv("SESSION_SECRET"), os.Getenv("PGPASSWORD")
	if len(key) != 44 || len(sess) != 64 || len(pg) != 48 {
		t.Fatalf("unexpected lengths %d %d %d", len(key), len(sess), len(pg))
	}
	st, err := os.Stat(filepath.Join(dir, "app.env"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("app.env perms: %v %v", st.Mode(), err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "pg_password"))
	if err != nil || string(b) != pg {
		t.Fatalf("pg_password mismatch")
	}

	// Second start reuses the same values; explicit env wins.
	t.Setenv("APP_ENCRYPTION_KEY", "")
	t.Setenv("SESSION_SECRET", "explicit")
	t.Setenv("PGPASSWORD", "")
	if err := EnsureSecretsFile(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("APP_ENCRYPTION_KEY") != key || os.Getenv("SESSION_SECRET") != "explicit" || os.Getenv("PGPASSWORD") != pg {
		t.Fatal("secrets not stable across starts")
	}
}

func TestEnsureSecretsFileDisabled(t *testing.T) {
	t.Setenv("APP_SECRETS_DIR", "")
	if err := EnsureSecretsFile(); err != nil {
		t.Fatal(err)
	}
}
