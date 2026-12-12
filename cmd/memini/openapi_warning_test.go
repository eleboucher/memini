package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/store"
)

// TestOpenAPIWarningCountsEveryKeySource pins that the boot warning about an
// unauthenticated API on a non-loopback address fires only when no credential
// of any kind is enforced: the env key, a keys file and a named key in the
// store each silence it.
func TestOpenAPIWarningCountsEveryKeySource(t *testing.T) {
	const warning = "the full API"
	tests := []struct {
		name     string
		envKey   string
		keysFile string
		dbKey    bool
		addr     string
		want     bool
	}{
		{name: "no keys", want: true},
		{name: "no keys on loopback", addr: "127.0.0.1:8080"},
		{name: "env key", envKey: "secret"},
		{name: "file key", keysFile: "keys:\n  - name: ci\n    secret: \"file-secret\"\n"},
		{name: "named key", dbKey: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			t.Setenv("MEMINI_BACKEND", "sqlite")
			t.Setenv("MEMINI_SQLITE_PATH", filepath.Join(t.TempDir(), "memini.db"))
			t.Setenv("MEMINI_EMBED_DIMS", "8")
			t.Setenv("MEMINI_UI_ENABLED", "false")
			t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-open-api-warning")
			t.Setenv("MEMINI_API_KEY", tt.envKey)
			if tt.keysFile != "" {
				t.Setenv("MEMINI_API_KEYS_FILE", writeAPIKeysFile(t, tt.keysFile))
			}
			if tt.addr != "" {
				t.Setenv("MEMINI_HTTP_ADDR", tt.addr)
			}

			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			var logBuf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logBuf, nil))
			reg := prometheus.NewRegistry()
			svc, st, deps, joinWorkers, cleanup, err := buildServiceStack(ctx, cfg, log, reg)
			if err != nil {
				t.Fatalf("buildServiceStack: %v", err)
			}
			t.Cleanup(func() { joinWorkers(); cleanup() })

			if tt.dbKey {
				ks, ok := st.(store.APIKeyStore)
				if !ok {
					t.Fatalf("sqlite store must implement store.APIKeyStore")
				}
				if err := ks.PutAPIKey(ctx, store.APIKey{
					Name: "named", Hash: sha256Hex("db-secret"), CreatedAt: time.Now().UTC(),
				}); err != nil {
					t.Fatalf("PutAPIKey: %v", err)
				}
			}

			if _, err := newServer(cfg, svc, st, deps, log, reg); err != nil {
				t.Fatalf("newServer: %v", err)
			}
			if got := strings.Contains(logBuf.String(), warning); got != tt.want {
				t.Errorf("open-API warning logged = %v, want %v; log:\n%s", got, tt.want, logBuf.String())
			}
		})
	}
}
