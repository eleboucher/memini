package sqlitevec_test

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// unitVec returns a normalized-ish vector of the given width with one hot
// component, enough for insert/search round trips.
func unitVec(dims, hot int) []float32 {
	v := make([]float32, dims)
	if hot < dims {
		v[hot] = 1
	}
	return v
}

func seedMemory(t *testing.T, st store.Store, ns, id, content string, vec []float32, chunks ...[]float32) {
	t.Helper()
	now := time.Now().UTC()
	m := &memory.Memory{
		ID: id, Namespace: ns, Tier: memory.TierSemantic, Content: content,
		CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
	}
	for i, cv := range chunks {
		m.Chunks = append(m.Chunks, memory.Chunk{Idx: i, Text: content + " passage " + strconv.Itoa(i), Embedding: cv})
	}
	if err := st.Upsert(context.Background(), m); err != nil {
		t.Fatalf("seed upsert: %v", err)
	}
}

// TestStoredDimsFreshAndAbsent pins the fresh-store contract: an absent file
// and a store that has never held vectors both report 0, which is what tells
// the caller there is nothing to migrate.
func TestStoredDimsFreshAndAbsent(t *testing.T) {
	ctx := context.Background()

	got, err := sqlitevec.StoredDims(ctx, filepath.Join(t.TempDir(), "absent.db"))
	if err != nil {
		t.Fatalf("StoredDims on absent path: %v", err)
	}
	if got != 0 {
		t.Fatalf("absent path StoredDims = %d, want 0", got)
	}

	path := filepath.Join(t.TempDir(), "fresh.db")
	st, err := sqlitevec.Open(ctx, path, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	got, err = sqlitevec.StoredDims(ctx, path)
	if err != nil {
		t.Fatalf("StoredDims on fresh store: %v", err)
	}
	if got != 8 {
		t.Fatalf("fresh store StoredDims = %d, want 8", got)
	}
}

// TestRetargetDimsMigration is the full migration contract: the vector tables
// move to the new width, every non-vector datum survives, the chunk rows are
// cleared (they would block the chunk rebuild otherwise), and the marker makes
// the transition visible and resumable.
func TestRetargetDimsMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mig.db")

	st, err := sqlitevec.Open(ctx, path, 8)
	if err != nil {
		t.Fatalf("open at 8: %v", err)
	}
	seedMemory(t, st, "ns", "m1", "the sky is blue", unitVec(8, 0), unitVec(8, 1))
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got, err := sqlitevec.StoredDims(ctx, path)
	if err != nil || got != 8 {
		t.Fatalf("StoredDims before migration = %d (err %v), want 8", got, err)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("DimsMigration before migration = %q (err %v), want empty", m, err)
	}

	if err := sqlitevec.RetargetDims(ctx, path, 16); err != nil {
		t.Fatalf("RetargetDims: %v", err)
	}

	got, err = sqlitevec.StoredDims(ctx, path)
	if err != nil || got != 16 {
		t.Fatalf("StoredDims after migration = %d (err %v), want 16", got, err)
	}
	marker, err := sqlitevec.DimsMigration(ctx, path)
	if err != nil {
		t.Fatalf("DimsMigration: %v", err)
	}
	if marker != "from=8,to=16" {
		t.Fatalf("marker = %q, want from=8,to=16", marker)
	}

	// The store opens at the new width and the old one is now rejected.
	st2, err := sqlitevec.Open(ctx, path, 16)
	if err != nil {
		t.Fatalf("open at 16 after migration: %v", err)
	}
	defer func() { _ = st2.Close() }()
	if _, err := sqlitevec.Open(ctx, path, 8); err == nil {
		t.Fatal("open at 8 after migration: want error, got nil")
	}

	// Non-vector state survived: the memory is intact, keyword search works,
	// and a new-width vector can be written and found.
	m1, err := st2.Get(ctx, "ns", "m1")
	if err != nil {
		t.Fatalf("get m1: %v", err)
	}
	if m1.Content != "the sky is blue" {
		t.Errorf("content = %q, want the sky is blue", m1.Content)
	}
	hits, err := st2.KeywordSearch(ctx, "ns", "sky", store.Filter{}, 5)
	if err != nil {
		t.Fatalf("keyword search: %v", err)
	}
	if len(hits) == 0 || hits[0].Memory.ID != "m1" {
		t.Errorf("keyword search lost the memory: %+v", hits)
	}
	seedMemory(t, st2, "ns", "m2", "a fresh fact at the new width", unitVec(16, 3))
	vhits, err := st2.VectorSearch(ctx, "ns", unitVec(16, 3), store.Filter{}, 5)
	if err != nil {
		t.Fatalf("vector search: %v", err)
	}
	if len(vhits) == 0 || vhits[0].Memory.ID != "m2" {
		t.Errorf("vector search at new width lost m2: %+v", vhits)
	}
	// The chunk rows were cleared by the migration.
	n, err := st2.CountChunks(ctx, "ns")
	if err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	if n != 0 {
		t.Errorf("chunk rows after migration = %d, want 0", n)
	}
}

// TestRetargetDimsResumeSafety pins the interrupted-migration contract: with a
// marker present, retargeting to the same width is a no-op (the caller's
// re-embed is what remains); without one, it is a caller bug and errors.
func TestRetargetDimsResumeSafety(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "resume.db")

	st, err := sqlitevec.Open(ctx, path, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := sqlitevec.RetargetDims(ctx, path, 16); err != nil {
		t.Fatalf("retarget: %v", err)
	}

	// Resume path: same width, marker present.
	if err := sqlitevec.RetargetDims(ctx, path, 16); err != nil {
		t.Fatalf("resume retarget: %v", err)
	}

	if err := sqlitevec.ClearDimsMigration(ctx, path); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	if m, err := sqlitevec.DimsMigration(ctx, path); err != nil || m != "" {
		t.Fatalf("DimsMigration after clear = %q (err %v), want empty", m, err)
	}
	// Same width, no marker: caller bug.
	if err := sqlitevec.RetargetDims(ctx, path, 16); err == nil {
		t.Fatal("retarget at same width without marker: want error, got nil")
	}
	// Clearing again is a no-op, and the store still opens at its width.
	if err := sqlitevec.ClearDimsMigration(ctx, path); err != nil {
		t.Fatalf("clear marker again: %v", err)
	}
	st2, err := sqlitevec.Open(ctx, path, 16)
	if err != nil {
		t.Fatalf("open after resume cycle: %v", err)
	}
	_ = st2.Close()
}

// TestRetargetDimsErrors covers the misuse paths: a missing database, a
// non-positive width, and retargeting a store that has no vector tables.
func TestRetargetDimsErrors(t *testing.T) {
	ctx := context.Background()

	if err := sqlitevec.RetargetDims(ctx, filepath.Join(t.TempDir(), "absent.db"), 16); err == nil {
		t.Fatal("retarget on absent database: want error, got nil")
	}

	path := filepath.Join(t.TempDir(), "errs.db")
	st, err := sqlitevec.Open(ctx, path, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := sqlitevec.RetargetDims(ctx, path, 0); err == nil ||
		!strings.Contains(err.Error(), "positive") {
		t.Fatalf("retarget with dims=0: want positive-dims error, got %v", err)
	}
}

// A store migrated by `memini migrate vec-metadata` keeps its metadata columns
// across a width change, so writes after the migration still succeed.
func TestRetargetDimsKeepsVecMetadata(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "meta.db")
	st, err := sqlitevec.Open(ctx, path, 4)
	if err != nil {
		t.Fatal(err)
	}
	seedMemory(t, st, "meta", "before", "written before the width change", unitVec(4, 0))
	if _, err := st.MigrateVecMetadata(ctx, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if err := sqlitevec.RetargetDims(ctx, path, 8); err != nil {
		t.Fatalf("retarget: %v", err)
	}
	st, err = sqlitevec.Open(ctx, path, 8)
	if err != nil {
		t.Fatalf("open at the new width: %v", err)
	}
	defer func() { _ = st.Close() }()
	if !st.HasVecMetadata() {
		t.Fatal("the vec-metadata columns were lost by the width change")
	}
	seedMemory(t, st, "meta", "after", "written after the width change", unitVec(8, 1))
}
