package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestG02DefaultsAndNegativeControls(t *testing.T) {
	dir := t.TempDir()
	for k, v := range map[string]string{"DATABASE_URL_FILE": "postgres://role@example.invalid/data", "DIGEST_KEY_FILE": strings.Repeat("x", 32), "DENY_LIST": "example"} {
		f := filepath.Join(dir, k)
		if err := os.WriteFile(f, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, f)
	}
	t.Setenv("SITE_ORIGIN", "https://web")
	t.Setenv("STONE_ENV", "production")
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("TRUSTED_PROXY", "172.19.0.0/16")
	c, err := Load()
	if err != nil || c.Idle != 30*time.Minute || c.Absolute != 8*time.Hour || c.Token != 30*time.Minute || c.FailureWindow != 900*time.Second || c.FailureLimit != 5 || c.IPLimit != 30 || c.IPWindow != time.Minute || c.Lock != 2*time.Second || c.Cache != 500*time.Millisecond || c.Request != 5*time.Second {
		t.Fatal("invalid defaults", err)
	}
	for k, v := range map[string]string{"SITE_ORIGIN": "http://web", "TRUSTED_PROXY": "0.0.0.0/0", "DIGEST_KEY_FILE": "/absent", "LOCAL_HTTP": "true", "DENY_LIST": "", "SESSION_IDLE": "31m", "SESSION_ABSOLUTE": "1s", "IP_LIMIT": "-1", "DB_POOL": "0", "REDIS_TIMEOUT": "1s", "TOKEN_TTL": "0s", "HASH_CONCURRENCY": "-1"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := Load(); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
	t.Setenv("STONE_ENV", "development")
	t.Setenv("LOCAL_HTTP", "true")
	t.Setenv("SITE_ORIGIN", "http://example.org")
	if _, err = Load(); err == nil {
		t.Fatal("nonloopback local HTTP")
	}
	t.Setenv("SITE_ORIGIN", "http://127.0.0.1:5173")
	if _, err = Load(); err != nil {
		t.Fatal(err)
	}
}
