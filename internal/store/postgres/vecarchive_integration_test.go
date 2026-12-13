//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// TestVectorArchive keeps a set, resizes the vector columns, writes at the
// new width, and restores the kept set at the old width for the memories
// whose content did not change.
func TestVectorArchive(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	const scratch = "memini_test_vec_archive"
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+scratch+` WITH (FORCE)`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+scratch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+scratch+` WITH (FORCE)`)
		_ = admin.Close(ctx)
	})
	u.Path = "/" + scratch

	st, err := postgres.Open(ctx, u.String(), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	now := time.Now().UTC()
	put := func(id, content string, vec []float32) {
		t.Helper()
		if err := st.Upsert(ctx, &memory.Memory{
			ID: id, Namespace: "ns", Content: content, Tier: memory.TierSemantic,
			Embedding: vec, CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
		}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	old := []float32{1, 0, 0, 0}
	put("same", "unchanged", old)
	put("edit", "before", old)

	unlock, err := st.LockVectorSwitch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if n, err := st.ArchiveVectors(ctx, "a", 4); err != nil || n != 2 {
		t.Fatalf("archive: n=%d err=%v", n, err)
	}
	if err := st.ResizeVectors(ctx, 3); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if d, err := st.VectorDims(ctx); err != nil || d != 3 {
		t.Fatalf("VectorDims after resize = %d (%v)", d, err)
	}
	if v, err := st.GetEmbedding(ctx, "ns", "same"); err != nil || len(v) != 0 {
		t.Fatalf("vector after the resize = %v (err %v), want none", v, err)
	}
	put("same", "unchanged", []float32{0, 1, 0})
	put("edit", "after", []float32{0, 1, 0})
	res, err := st.VectorSearch(ctx, "ns", []float32{0, 1, 0}, store.Filter{Now: now}, 5)
	if err != nil || len(res) != 2 {
		t.Fatalf("vector search at the new width: %d results, err %v", len(res), err)
	}

	if _, err := st.ArchiveVectors(ctx, "a", 3); err != nil {
		t.Fatal(err)
	}
	if err := st.ResizeVectors(ctx, 4); err != nil {
		t.Fatal(err)
	}
	refs, err := st.RestoreVectors(ctx, "a", 4)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if len(refs) != 1 || refs[0].ID != "same" {
		t.Fatalf("restored %v, want only same", refs)
	}
	if v, err := st.GetEmbedding(ctx, "ns", "same"); err != nil || !slices.Equal(v, old) {
		t.Fatalf("restored vector = %v (err %v), want %v", v, err, old)
	}
	sets, err := st.ListVectorSets(ctx)
	if err != nil || len(sets) != 2 {
		t.Fatalf("sets = %+v (%v), want a/3 and a/4", sets, err)
	}
	if n, err := st.DropVectorSet(ctx, "a", 4); err != nil || n != 2 {
		t.Fatalf("drop: n=%d err=%v", n, err)
	}
}
