//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

const vchordDims = 8

// plannerDSN makes the planner take the vector index even on a table of a few
// hundred rows, so a search exercises the index's probes check.
func plannerDSN(dsn string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "enable_seqscan=off&enable_bitmapscan=off&enable_sort=off"
}

func vecIndexDef(t *testing.T, dsn, index string) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var def string
	if err := conn.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, index).Scan(&def); err != nil {
		t.Fatalf("indexdef of %s: %v", index, err)
	}
	return def
}

func execSQL(t *testing.T, dsn string, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, stmt := range stmts {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func seedVectors(t *testing.T, st *postgres.Store, n int) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range n {
		vec := make([]float32, vchordDims)
		for j := range vec {
			vec[j] = rng.Float32()
		}
		if err := st.Upsert(ctx, &memory.Memory{
			ID: "m" + strconv.Itoa(i), Namespace: "ns", Tier: memory.TierSemantic, Content: "fact " + strconv.Itoa(i),
			CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: vec,
		}); err != nil {
			t.Fatalf("upsert %d: %v", i, err)
		}
	}
}

func vectorSearch(st *postgres.Store) error {
	got, err := st.VectorSearch(context.Background(), "ns", make([]float32, vchordDims), store.Filter{Now: time.Now().UTC()}, 5)
	if err == nil && len(got) == 0 {
		return errors.New("no hits from a seeded namespace")
	}
	return err
}

// With neither option the two vector indexes are defined as they always were.
func TestVchordUnsetKeepsTheIndexDefinition(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_unset")
	st, err := postgres.Open(context.Background(), dsn, vchordDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = st.Close() }()
	for index, want := range map[string]string{
		"idx_memories_vec":      "CREATE INDEX idx_memories_vec ON public.memories USING vchordrq (embedding vector_l2_ops)",
		"idx_memory_chunks_vec": "CREATE INDEX idx_memory_chunks_vec ON public.memory_chunks USING vchordrq (embedding vector_l2_ops)",
	} {
		if got := vecIndexDef(t, dsn, index); got != want {
			t.Errorf("%s = %q, want %q", index, got, want)
		}
	}
}

// A new database opened with lists gets partitioned indexes that carry the
// probes as their fallback, so a process without either option (an older pod
// in a rollout) can still search them.
func TestVchordListsOnANewDatabase(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_lists")
	ctx := context.Background()
	st, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims,
		postgres.WithVchordLists([]int{4}), postgres.WithVchordProbes([]int{2}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	seedVectors(t, st, 200)
	if err := vectorSearch(st); err != nil {
		t.Fatalf("search with lists and probes: %v", err)
	}
	_ = st.Close()
	for _, index := range []string{"idx_memories_vec", "idx_memory_chunks_vec"} {
		def := vecIndexDef(t, dsn, index)
		if !strings.Contains(def, "lists = [4]") || !strings.Contains(def, "probes='2'") {
			t.Errorf("%s = %q, want lists = [4] and probes='2'", index, def)
		}
	}

	plain, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims)
	if err != nil {
		t.Fatalf("reopen without options: %v", err)
	}
	defer func() { _ = plain.Close() }()
	if err := vectorSearch(plain); err != nil {
		t.Fatalf("search without options on a partitioned index: %v", err)
	}
}

// The probes option reaches the pooled connections: with the index's own
// fallback removed, only a store opened with probes can search.
func TestVchordProbesAreSetOnPooledConnections(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_probes")
	ctx := context.Background()
	st, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims,
		postgres.WithVchordLists([]int{4}), postgres.WithVchordProbes([]int{2}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	seedVectors(t, st, 200)
	_ = st.Close()
	execSQL(t, dsn,
		`ALTER INDEX idx_memories_vec RESET (probes)`,
		`ALTER INDEX idx_memory_chunks_vec RESET (probes)`)

	plain, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims)
	if err != nil {
		t.Fatalf("open without options: %v", err)
	}
	err = vectorSearch(plain)
	_ = plain.Close()
	if err == nil || !strings.Contains(err.Error(), "probes") {
		t.Fatalf("search with no probes anywhere: err = %v, want VectorChord's probes error "+
			"(otherwise this test is not exercising the index)", err)
	}

	probed, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims, postgres.WithVchordProbes([]int{3}))
	if err != nil {
		t.Fatalf("open with probes: %v", err)
	}
	defer func() { _ = probed.Close() }()
	for range 8 { // more than one pooled connection's worth of calls
		if err := vectorSearch(probed); err != nil {
			t.Fatalf("search with probes set by the store: %v", err)
		}
	}
}

// An existing index is never rebuilt, and options that do not fit it are not
// applied: the store keeps working exactly as it did.
func TestVchordOptionsLeaveAnExistingIndexAlone(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_existing")
	ctx := context.Background()
	st, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	seedVectors(t, st, 200)
	_ = st.Close()
	before := vecIndexDef(t, dsn, "idx_memories_vec")

	for name, opts := range map[string][]postgres.Option{
		"lists and probes": {postgres.WithVchordLists([]int{4}), postgres.WithVchordProbes([]int{2})},
		"probes only":      {postgres.WithVchordProbes([]int{2})},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims, opts...)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer func() { _ = st.Close() }()
			if got := vecIndexDef(t, dsn, "idx_memories_vec"); got != before {
				t.Fatalf("index changed to %q, was %q", got, before)
			}
			// Probes on an unpartitioned index would fail every search.
			if err := vectorSearch(st); err != nil {
				t.Fatalf("search: %v", err)
			}
		})
	}
}

func TestVchordListsNeedMatchingProbes(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_mismatch")
	_, err := postgres.Open(context.Background(), dsn, vchordDims, postgres.WithVchordLists([]int{4}))
	if err == nil {
		t.Fatal("lists without probes accepted: the index would refuse every search")
	}
}

// The rebuild the upgrade notes give an operator: build the partitioned index
// beside the old one, swap, keep the name. A store with no options (an older
// pod) searches before and after, and one with probes picks the new index up.
func TestVchordOperatorRebuild(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_vchord_rebuild")
	ctx := context.Background()
	plain, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = plain.Close() }()
	seedVectors(t, plain, 200)
	if err := vectorSearch(plain); err != nil {
		t.Fatalf("search before the rebuild: %v", err)
	}

	for _, idx := range []struct{ name, table string }{
		{"idx_memories_vec", "memories"},
		{"idx_memory_chunks_vec", "memory_chunks"},
	} {
		execSQL(t, dsn,
			`CREATE INDEX CONCURRENTLY `+idx.name+`_new ON `+idx.table+` USING vchordrq (embedding vector_l2_ops) WITH (options = $$
[build.internal]
lists = [4]
$$, probes = '2')`,
			`BEGIN`,
			`DROP INDEX `+idx.name,
			`ALTER INDEX `+idx.name+`_new RENAME TO `+idx.name,
			`COMMIT`)
	}
	if def := vecIndexDef(t, dsn, "idx_memories_vec"); !strings.Contains(def, "lists = [4]") {
		t.Fatalf("idx_memories_vec = %q, want the partitioned index under the original name", def)
	}
	if err := vectorSearch(plain); err != nil {
		t.Fatalf("search from a store without options after the rebuild: %v", err)
	}

	probed, err := postgres.Open(ctx, plannerDSN(dsn), vchordDims,
		postgres.WithVchordLists([]int{4}), postgres.WithVchordProbes([]int{3}))
	if err != nil {
		t.Fatalf("open with lists and probes: %v", err)
	}
	defer func() { _ = probed.Close() }()
	if err := vectorSearch(probed); err != nil {
		t.Fatalf("search with probes after the rebuild: %v", err)
	}
}
