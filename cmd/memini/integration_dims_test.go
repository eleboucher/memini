//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/logging"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// seedDimsStoreForIntegration opens a store of the given backend at the given
// width, upserts one memory carrying an old-width vector, records the model,
// and closes it again — the state a deployment lands in when it changes
// MEMINI_EMBED_DIMS (or points at a different-width model) across a restart.
func seedDimsStoreForIntegration(t *testing.T, backend, dsnOrPath string, dims int) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	vec := make([]float32, dims)
	vec[0] = 1
	m := &memory.Memory{
		ID: "m1", Namespace: "it-dims", Tier: memory.TierSemantic,
		Content: "the sky is blue", CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
		Embedding: vec,
	}
	switch backend {
	case "sqlite":
		st, err := sqlitevec.Open(ctx, dsnOrPath, dims)
		if err != nil {
			t.Fatalf("seed open: %v", err)
		}
		defer func() { _ = st.Close() }()
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("seed upsert: %v", err)
		}
		if err := st.SetEmbedModel(ctx, "fake-old"); err != nil {
			t.Fatalf("seed model: %v", err)
		}
	case "postgres":
		st, err := postgres.Open(ctx, dsnOrPath, dims)
		if err != nil {
			t.Fatalf("seed open: %v", err)
		}
		defer func() { _ = st.Close() }()
		if err := st.Upsert(ctx, m); err != nil {
			t.Fatalf("seed upsert: %v", err)
		}
		if err := st.SetEmbedModel(ctx, "fake-old"); err != nil {
			t.Fatalf("seed model: %v", err)
		}
	}
}

// TestIntegrationDimsMigrationAtStartup boots the real service stack against a
// store whose vectors were built at another width, with
// MEMINI_REEMBED_ON_DIMS_CHANGE=true: the migration must run during startup,
// the stack must come up, and recall must work at the new width. SQLite always
// runs; Postgres runs when MEMINI_TEST_POSTGRES_DSN is set.
func TestIntegrationDimsMigrationAtStartup(t *testing.T) {
	run := func(t *testing.T, backend string) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)

		var dsnOrPath string
		if backend == "sqlite" {
			dsnOrPath = filepath.Join(t.TempDir(), "memini.db")
		} else {
			dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("set MEMINI_TEST_POSTGRES_DSN to run the Postgres backend")
			}
			dsnOrPath = freshPostgresDB(t, dsn)
		}
		seedDimsStoreForIntegration(t, backend, dsnOrPath, 32)

		embed := fakeEmbedServer(t) // serves embedDims (64) vectors
		t.Setenv("MEMINI_BACKEND", backend)
		if backend == "sqlite" {
			t.Setenv("MEMINI_SQLITE_PATH", dsnOrPath)
		} else {
			t.Setenv("MEMINI_POSTGRES_DSN", dsnOrPath)
		}
		t.Setenv("MEMINI_EMBED_BASE_URL", embed.URL+"/v1")
		t.Setenv("MEMINI_EMBED_MODEL", "fake")
		t.Setenv("MEMINI_EMBED_DIMS", fmt.Sprint(embedDims))
		t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "true")
		t.Setenv("MEMINI_API_KEY", "secret-token")
		t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-dims")
		t.Setenv("MEMINI_UI_ENABLED", "false")

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		log := logging.New("error", "text")
		reg := prometheus.NewRegistry()

		svc, st, deps, joinWorkers, cleanup, err := buildServiceStack(ctx, cfg, log, reg)
		if err != nil {
			t.Fatalf("buildServiceStack with dims migration: %v", err)
		}
		t.Cleanup(func() { joinWorkers(); cleanup() })
		_ = svc
		_ = deps

		// The migration healed the store: the recorded model is the configured
		// one, the width moved, the marker cleared, and the seeded memory is
		// findable by vector search at the new width.
		ems, ok := st.(store.EmbedModelStore)
		if !ok {
			t.Fatal("store does not record its embedding model")
		}
		if model, err := ems.EmbedModel(ctx); err != nil || model != "fake" {
			t.Errorf("recorded model = %q (err %v), want fake", model, err)
		}
		var stored int
		switch backend {
		case "sqlite":
			stored, err = sqlitevec.StoredDims(ctx, dsnOrPath)
		case "postgres":
			stored, err = postgres.StoredDims(ctx, dsnOrPath)
		}
		if err != nil || stored != embedDims {
			t.Errorf("stored dims = %d (err %v), want %d", stored, err, embedDims)
		}
		vec, err := fakeEmbedFor(ctx, embedDims, "the sky is blue")
		if err != nil {
			t.Fatalf("embed query: %v", err)
		}
		hits, err := st.VectorSearch(ctx, "it-dims", vec, store.Filter{}, 5)
		if err != nil {
			t.Fatalf("vector search after migration: %v", err)
		}
		if len(hits) == 0 || hits[0].Memory.ID != "m1" {
			t.Errorf("memory not findable after migration: %+v", hits)
		}
	}
	t.Run("sqlite", func(t *testing.T) { run(t, "sqlite") })
	t.Run("postgres", func(t *testing.T) { run(t, "postgres") })
}

// TestIntegrationDimsMigrationRefusedWithoutOptIn pins the loud refusal on the
// real startup path: without MEMINI_REEMBED_ON_DIMS_CHANGE the stack must not
// come up against a store of another width, and must not have touched it.
func TestIntegrationDimsMigrationRefusedWithoutOptIn(t *testing.T) {
	run := func(t *testing.T, backend string) {
		ctx := context.Background()
		var dsnOrPath string
		if backend == "sqlite" {
			dsnOrPath = filepath.Join(t.TempDir(), "memini.db")
		} else {
			dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("set MEMINI_TEST_POSTGRES_DSN to run the Postgres backend")
			}
			dsnOrPath = freshPostgresDB(t, dsn)
		}
		seedDimsStoreForIntegration(t, backend, dsnOrPath, 32)

		t.Setenv("MEMINI_BACKEND", backend)
		if backend == "sqlite" {
			t.Setenv("MEMINI_SQLITE_PATH", dsnOrPath)
		} else {
			t.Setenv("MEMINI_POSTGRES_DSN", dsnOrPath)
		}
		t.Setenv("MEMINI_EMBED_BASE_URL", "http://127.0.0.1:1")
		t.Setenv("MEMINI_EMBED_MODEL", "fake")
		t.Setenv("MEMINI_EMBED_DIMS", fmt.Sprint(embedDims))
		// MEMINI_REEMBED_ON_DIMS_CHANGE deliberately unset.
		t.Setenv("MEMINI_REEMBED_ON_DIMS_CHANGE", "")
		if err := os.Unsetenv("MEMINI_REEMBED_ON_DIMS_CHANGE"); err != nil {
			t.Fatalf("unset env: %v", err)
		}
		t.Setenv("MEMINI_API_KEY", "secret-token")
		t.Setenv("MEMINI_DEFAULT_NAMESPACE", "it-dims")
		t.Setenv("MEMINI_UI_ENABLED", "false")

		cfg, err := config.Load()
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		log := logging.New("error", "text")
		reg := prometheus.NewRegistry()

		_, _, _, _, _, err = buildServiceStack(ctx, cfg, log, reg)
		if err == nil {
			t.Fatal("buildServiceStack without opt-in: want error, got nil")
		}
		if !strings.Contains(err.Error(), "MEMINI_REEMBED_ON_DIMS_CHANGE") {
			t.Errorf("error %q missing MEMINI_REEMBED_ON_DIMS_CHANGE", err)
		}
		// The refusal must not have touched the store.
		var stored int
		switch backend {
		case "sqlite":
			stored, err = sqlitevec.StoredDims(ctx, dsnOrPath)
		case "postgres":
			stored, err = postgres.StoredDims(ctx, dsnOrPath)
		}
		if err != nil || stored != 32 {
			t.Errorf("stored dims after refusal = %d (err %v), want unchanged 32", stored, err)
		}
	}
	t.Run("sqlite", func(t *testing.T) { run(t, "sqlite") })
	t.Run("postgres", func(t *testing.T) { run(t, "postgres") })
}

// fakeEmbedFor produces one vector through the same deterministic embedder the
// fake server serves, so a query can be matched against stored vectors.
func fakeEmbedFor(ctx context.Context, dims int, text string) ([]float32, error) {
	vecs, err := embedtest.New(dims).Embed(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}
