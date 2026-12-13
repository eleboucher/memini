package sqlitevec_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

func putVec(t *testing.T, st *sqlitevec.Store, id, content string, vec []float32) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	if err := st.Upsert(context.Background(), &memory.Memory{
		ID: id, Namespace: "ns", Content: content, Tier: memory.TierSemantic,
		Embedding: vec, CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
	}); err != nil {
		t.Fatalf("upsert %s: %v", id, err)
	}
}

// Switching from model a to b and back restores a's vectors for memories whose
// content did not change, and leaves the others for re-embedding.
func TestVectorArchiveRoundTrip(t *testing.T) {
	for _, migrated := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "vec-metadata"}[migrated], func(t *testing.T) {
			vectorArchiveRoundTrip(t, migrated)
		})
	}
}

func vectorArchiveRoundTrip(t *testing.T, migrated bool) {
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "arch.db"), 4)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if migrated {
		if _, err := st.MigrateVecMetadata(ctx, true, nil); err != nil {
			t.Fatal(err)
		}
	}

	aVec := []float32{1, 0, 0, 0}
	putVec(t, st, "m1", "kept unchanged", aVec)
	putVec(t, st, "m2", "edited later", aVec)
	if n, err := st.ArchiveVectors(ctx, "model-a", 4); err != nil || n != 2 {
		t.Fatalf("archive a: n=%d err=%v", n, err)
	}

	// Under model b: new vectors, m2 edited, m3 written.
	bVec := []float32{0, 1, 0, 0}
	putVec(t, st, "m1", "kept unchanged", bVec)
	putVec(t, st, "m2", "edited later, differently", bVec)
	putVec(t, st, "m3", "written under b", bVec)

	if n, err := st.ArchiveVectors(ctx, "model-b", 4); err != nil || n != 3 {
		t.Fatalf("archive b: n=%d err=%v", n, err)
	}
	refs, err := st.RestoreVectors(ctx, "model-a", 4)
	if err != nil {
		t.Fatalf("restore a: %v", err)
	}
	if len(refs) != 1 || refs[0] != (store.MemoryRef{Namespace: "ns", ID: "m1"}) {
		t.Fatalf("restored %v, want only m1", refs)
	}
	got, err := st.GetEmbedding(ctx, "ns", "m1")
	if err != nil || !slices.Equal(got, aVec) {
		t.Fatalf("m1 vector after restore = %v (err %v), want %v", got, err, aVec)
	}

	sets, err := st.ListVectorSets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 2 || sets[0].Model != "model-a" || sets[0].Rows != 2 || sets[1].Model != "model-b" || sets[1].Rows != 3 {
		t.Fatalf("sets after restoring a = %+v, want model-a/4 (2 rows) still kept and model-b/4 (3 rows)", sets)
	}
	if n, err := st.DropVectorSet(ctx, "model-b", 4); err != nil || n != 3 {
		t.Fatalf("drop b: n=%d err=%v", n, err)
	}
}

// A width change is refused at Open unless the caller asked to resize, and a
// resize leaves empty tables at the new width that accept new vectors.
func TestVectorResize(t *testing.T) {
	for _, migrated := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "vec-metadata"}[migrated], func(t *testing.T) {
			vectorResize(t, migrated)
		})
	}
}

func vectorResize(t *testing.T, migrated bool) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "resize.db")
	st, err := sqlitevec.Open(ctx, path, 4)
	if err != nil {
		t.Fatal(err)
	}
	if migrated {
		if _, err := st.MigrateVecMetadata(ctx, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	putVec(t, st, "m1", "a memory", []float32{1, 0, 0, 0})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := sqlitevec.Open(ctx, path, 3); err == nil {
		t.Fatal("open at another width without WithVectorResize must fail")
	}
	st, err = sqlitevec.Open(ctx, path, 3, sqlitevec.WithVectorResize())
	if err != nil {
		t.Fatalf("open with WithVectorResize: %v", err)
	}
	defer func() { _ = st.Close() }()
	if d, err := st.VectorDims(ctx); err != nil || d != 4 {
		t.Fatalf("VectorDims before resize = %d (err %v), want 4", d, err)
	}
	if n, err := st.ArchiveVectors(ctx, "model-a", 4); err != nil || n != 1 {
		t.Fatalf("archive: n=%d err=%v", n, err)
	}
	if err := st.ResizeVectors(ctx, 3); err != nil {
		t.Fatalf("resize: %v", err)
	}
	if d, err := st.VectorDims(ctx); err != nil || d != 3 {
		t.Fatalf("VectorDims after resize = %d (err %v), want 3", d, err)
	}
	if st.HasVecMetadata() != migrated {
		t.Fatalf("HasVecMetadata after resize = %v, want %v", st.HasVecMetadata(), migrated)
	}
	if v, _ := st.GetEmbedding(ctx, "ns", "m1"); len(v) != 0 {
		t.Fatalf("m1 still has a vector after resize: %v", v)
	}
	putVec(t, st, "m1", "a memory", []float32{0, 1, 0})
	if v, _ := st.GetEmbedding(ctx, "ns", "m1"); len(v) != 3 {
		t.Fatalf("vector at the new width = %v", v)
	}
	if sets, _ := st.ListVectorSets(ctx); len(sets) != 1 || sets[0].Dims != 4 {
		t.Fatalf("the 4-wide set must stay archived: %+v", sets)
	}
}
