package maintenance_test

import (
	"context"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// rewrite changes memory "a"'s content so the store records a revision.
func rewrite(t *testing.T, st *sqlitevec.Store, content string, at time.Time) {
	t.Helper()
	ctx := store.WithRevisionCause(context.Background(), store.RevisionCause{At: at})
	m, err := st.Get(ctx, "ns", "a")
	if err != nil {
		t.Fatal(err)
	}
	m.Content, m.Embedding = content, []float32{1, 0, 0, 0}
	if err := st.Upsert(ctx, m); err != nil {
		t.Fatal(err)
	}
}

// revCount returns how many revisions memory "a" has.
func revCount(t *testing.T, st *sqlitevec.Store) int {
	t.Helper()
	revs, err := st.ListRevisions(context.Background(), "ns", "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	return len(revs)
}

func TestPruneRevisionsByAgeAndCount(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	now := time.Now().UTC()
	put(t, st, "a", memory.TierSemantic, "v0", 0.5)
	rewrite(t, st, "v1", now.Add(-181*24*time.Hour))
	rewrite(t, st, "v2", now.Add(-179*24*time.Hour))
	rewrite(t, st, "v3", now)

	n, err := maintenance.PruneRevisions(ctx, st, now, 4320*time.Hour, 0)
	if err != nil || n != 1 || revCount(t, st) != 2 {
		t.Fatalf("age prune removed %d (%v), %d left; want 1 removed, 2 left", n, err, revCount(t, st))
	}
	n, err = maintenance.PruneRevisions(ctx, st, now, 0, 1)
	if err != nil || n != 1 || revCount(t, st) != 1 {
		t.Fatalf("count prune removed %d (%v), %d left; want 1 removed, 1 left", n, err, revCount(t, st))
	}
	if n, err = maintenance.PruneRevisions(ctx, st, now, 0, 0); err != nil || n != 0 {
		t.Fatalf("both bounds off removed %d (%v), want 0", n, err)
	}
}

// A tombstone keeps its revisions until tombstone GC hard-deletes the row.
// Checked by re-creating the id: a surviving revision would reattach to it.
func TestTombstoneKeepsRevisionsUntilGC(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	st := openStore(t)
	put(t, st, "a", memory.TierSemantic, "v0", 0.5)
	rewrite(t, st, "v1", now)
	if err := st.SetSuperseded(ctx, "ns", "a", "b"); err != nil {
		t.Fatal(err)
	}
	if revCount(t, st) != 1 {
		t.Fatal("superseding a memory dropped its revisions")
	}
	if n, err := maintenance.PurgeTombstones(ctx, st, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("gc = %d, %v", n, err)
	}
	put(t, st, "a", memory.TierSemantic, "reborn", 0.5)
	if got := revCount(t, st); got != 0 {
		t.Fatalf("%d revisions survived tombstone GC", got)
	}
}
