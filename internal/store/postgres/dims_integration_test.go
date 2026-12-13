//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// scratchDimsDB creates a uniquely-named database on the server addressed by
// the test DSN and returns a DSN pointing at it; it is dropped on test
// cleanup. The migration tests must not run against the shared conformance
// database: its columns are fixed at another width, and retargeting would
// rewrite it under the conformance suite's feet.
func scratchDimsDB(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	ctx := context.Background()
	name := "memini_test_dims_" + randomSuffix(t)
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect for scratch db: %v", err)
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		t.Fatalf("drop stale scratch database: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u.Path = "/" + name
	return u.String()
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	return strings.ToLower(strings.NewReplacer("/", "_", "-", "_", " ", "_").Replace(t.Name()))
}

func seedDimsMemory(t *testing.T, dsn string, dims int, content string, hot int) {
	t.Helper()
	ctx := context.Background()
	st, err := postgres.Open(ctx, dsn, dims)
	if err != nil {
		t.Fatalf("open seed store at %d: %v", dims, err)
	}
	defer func() { _ = st.Close() }()
	vec := make([]float32, dims)
	vec[hot] = 1
	now := time.Now().UTC()
	m := &memory.Memory{
		ID: "m1", Namespace: "ns", Tier: memory.TierSemantic, Content: content,
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
		Chunks: []memory.Chunk{{Idx: 0, Text: content + " passage 0", Embedding: vec}},
	}
	if err := st.Upsert(ctx, m); err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
	if err := st.SetEmbedModel(ctx, "model-a"); err != nil {
		t.Fatalf("seed model: %v", err)
	}
}

// TestDimsMigrationPrimitivesOnPostgres runs the migration contract against a
// real Postgres+VectorChord instance: the vector columns move to the new
// width, non-vector state survives, chunk rows clear, the marker is written
// and resumable, and the old width is rejected afterwards.
func TestDimsMigrationPrimitivesOnPostgres(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	scratch := scratchDimsDB(t, dsn)
	seedDimsMemory(t, scratch, 8, "the sky is blue", 0)

	got, err := postgres.StoredDims(ctx, scratch)
	if err != nil || got != 8 {
		t.Fatalf("StoredDims before migration = %d (err %v), want 8", got, err)
	}
	if m, err := postgres.DimsMigration(ctx, scratch); err != nil || m != "" {
		t.Fatalf("DimsMigration before migration = %q (err %v), want empty", m, err)
	}

	if err := postgres.RetargetDims(ctx, scratch, 16); err != nil {
		t.Fatalf("RetargetDims: %v", err)
	}

	got, err = postgres.StoredDims(ctx, scratch)
	if err != nil || got != 16 {
		t.Fatalf("StoredDims after migration = %d (err %v), want 16", got, err)
	}
	marker, err := postgres.DimsMigration(ctx, scratch)
	if err != nil || marker != "from=8,to=16" {
		t.Fatalf("marker = %q (err %v), want from=8,to=16", marker, err)
	}

	// The store opens at the new width; the old one is rejected.
	st, err := postgres.Open(ctx, scratch, 16)
	if err != nil {
		t.Fatalf("open at 16 after migration: %v", err)
	}
	defer func() { _ = st.Close() }()
	if _, err := postgres.Open(ctx, scratch, 8); err == nil {
		t.Fatal("open at 8 after migration: want error, got nil")
	}

	// Non-vector state survived, and a new-width vector writes and searches.
	m1, err := st.Get(ctx, "ns", "m1")
	if err != nil {
		t.Fatalf("get m1: %v", err)
	}
	if m1.Content != "the sky is blue" {
		t.Errorf("content = %q, want the sky is blue", m1.Content)
	}
	vec := make([]float32, 16)
	vec[3] = 1
	// The seed's old-width vector was dropped by the migration, so the first
	// thing the new width can find is a freshly written memory.
	now := time.Now().UTC()
	fresh := &memory.Memory{
		ID: "m2", Namespace: "ns", Tier: memory.TierSemantic, Content: "a fresh fact at the new width",
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
	}
	if err := st.Upsert(ctx, fresh); err != nil {
		t.Fatalf("upsert m2: %v", err)
	}
	hits, err := st.VectorSearch(ctx, "ns", vec, store.Filter{}, 5)
	if err != nil {
		t.Fatalf("vector search after m2: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != "m2" {
		t.Errorf("vector search at new width lost m2: %+v", hits)
	}
	// The migration cleared the chunk rows (the seed carried one).
	n, err := st.CountChunks(ctx, "ns")
	if err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	if n != 0 {
		t.Errorf("chunk rows after migration = %d, want 0", n)
	}

	// Resume safety and marker clearing.
	if err := postgres.RetargetDims(ctx, scratch, 16); err != nil {
		t.Fatalf("resume retarget: %v", err)
	}
	if err := postgres.ClearDimsMigration(ctx, scratch); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	if m, err := postgres.DimsMigration(ctx, scratch); err != nil || m != "" {
		t.Fatalf("DimsMigration after clear = %q (err %v), want empty", m, err)
	}
	if err := postgres.RetargetDims(ctx, scratch, 16); err == nil {
		t.Fatal("retarget at same width without marker: want error, got nil")
	}
	// The marker-free store still opens.
	st2, err := postgres.Open(ctx, scratch, 16)
	if err != nil {
		t.Fatalf("open after resume cycle: %v", err)
	}
	_ = st2.Close()
}

// TestOpenRejectsDimsMismatchOnPostgres pins the guard that keeps a
// misconfigured width from writing opaque pgvector dimension errors: Open must
// refuse and name both widths and the migration escape hatches.
func TestOpenRejectsDimsMismatchOnPostgres(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	scratch := scratchDimsDB(t, dsn)
	seedDimsMemory(t, scratch, 8, "the sky is blue", 0)

	_, err := postgres.Open(ctx, scratch, 16)
	if err == nil {
		t.Fatal("open with dims=16 on an 8-dim store: want error, got nil")
	}
	for _, want := range []string{"8", "16", "MEMINI_REEMBED_ON_DIMS_CHANGE", "memini reembed --dims-changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	// The configured width matching the data still opens.
	st, err := postgres.Open(ctx, scratch, 8)
	if err != nil {
		t.Fatalf("open with matching dims=8: %v", err)
	}
	_ = st.Close()
}

// A width change keeps an index built with VectorChord lists and stored probes
// instead of recreating it with the defaults.
func TestRetargetDimsKeepsIndexOptions(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	scratch := scratchDimsDB(t, dsn)
	st, err := postgres.Open(ctx, scratch, 8, postgres.WithVchordLists([]int{4}), postgres.WithVchordProbes([]int{2}))
	if err != nil {
		t.Fatalf("open with lists: %v", err)
	}
	_ = st.Close()
	def := func() string {
		t.Helper()
		conn, err := pgx.Connect(ctx, scratch)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		var d string
		if err := conn.QueryRow(ctx, `SELECT pg_get_indexdef('idx_memories_vec'::regclass)`).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	before := def()
	if !strings.Contains(before, "lists") {
		t.Fatalf("the index was not built with lists: %s", before)
	}
	if err := postgres.RetargetDims(ctx, scratch, 16); err != nil {
		t.Fatalf("retarget: %v", err)
	}
	if after := def(); after != before {
		t.Fatalf("index definition changed across the width change:\nbefore %s\nafter  %s", before, after)
	}
}
