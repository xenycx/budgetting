package config

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// EnsureSecretsFile supports hosts where secrets should never be typed or
// passed around (e.g. a PaaS stack). When APP_SECRETS_DIR is set:
//
//   - on first start it generates APP_ENCRYPTION_KEY, SESSION_SECRET and a
//     Postgres password into <dir>/app.env (0600), plus <dir>/pg_password
//     (0644) for the postgres container's POSTGRES_PASSWORD_FILE;
//   - on every start it loads app.env into the environment for variables that
//     are not already set, and exports PGPASSWORD so pgx can connect with a
//     password-less DATABASE_URL.
//
// Values are never logged. Losing the directory means losing access to sealed
// secrets (Google/AI credentials, refresh tokens) — back it up with the DB.
func EnsureSecretsFile() error {
	dir := os.Getenv("APP_SECRETS_DIR")
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	envPath := filepath.Join(dir, "app.env")
	if _, err := os.Stat(envPath); errors.Is(err, fs.ErrNotExist) {
		if err := generateSecrets(dir, envPath); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	vals, err := readEnvFile(envPath)
	if err != nil {
		return err
	}
	for k, v := range vals {
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	if os.Getenv("PGPASSWORD") == "" && vals["POSTGRES_PASSWORD"] != "" {
		_ = os.Setenv("PGPASSWORD", vals["POSTGRES_PASSWORD"])
	}
	return nil
}

func generateSecrets(dir, envPath string) error {
	key := make([]byte, 32)
	sess := make([]byte, 32)
	pg := make([]byte, 24)
	for _, b := range [][]byte{key, sess, pg} {
		if _, err := rand.Read(b); err != nil {
			return fmt.Errorf("secrets: %w", err)
		}
	}
	pgPass := hex.EncodeToString(pg)
	body := "# Generated on first start. Back this file up; do not edit.\n" +
		"APP_ENCRYPTION_KEY=" + base64.StdEncoding.EncodeToString(key) + "\n" +
		"SESSION_SECRET=" + hex.EncodeToString(sess) + "\n" +
		"POSTGRES_PASSWORD=" + pgPass + "\n"
	if err := writeAtomic(filepath.Join(dir, "pg_password"), pgPass, 0o644); err != nil {
		return err
	}
	return writeAtomic(envPath, body, 0o600)
}

func writeAtomic(path, content string, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return fmt.Errorf("secrets: write: %w", err)
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return fmt.Errorf("secrets: chmod: %w", err)
	}
	return os.Rename(tmp, path)
}

func readEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, sc.Err()
}
