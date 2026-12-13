package service_test

import (
	"path/filepath"
	"testing"

	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// fixedRecallWant is recall's result ids and order on the fixed corpus, by
// query name.
var fixedRecallWant = map[string]string{
	"deploy":       "m16 m01 m17 m02 m22 m04 m11 m10 m07 m12",
	"deploy-k3":    "m16 m17 m22",
	"postgres":     "m17 m07 m19 m15 m24 m05 m23 m08 m12 m04",
	"keyword-ties": "m16 m12 m07 m23 m05 m04 m01 m10 m14 m24",
	"durable-only": "m17 m07 m19 m04 m13 m01 m23 m16",
	"subtree":      "m19 m18 m21 m24 m17 m15 m07 m22 m05 m12",
	"explicit-ns":  "m01 m20 m22 m11 m10 m02 m24 m23 m15 m14",
	"superseded":   "m16 m17 m01 m09 m22 m04 m11 m10 m02 m07",
	"prompt":       "m16 m17 m22 m11 m04 m01 m10 m07 m02 m15",
}

// TestRecallEqualityFixedCorpus pins recall's result ids and order on the fixed
// corpus, so a change to how the search legs load rows cannot change results.
// The Postgres twin is in internal/store/postgres.
func TestRecallEqualityFixedCorpus(t *testing.T) {
	st, err := sqlitevec.Open(t.Context(), filepath.Join(t.TempDir(), "eq.db"), recalltest.Dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recalltest.SeedFixed(t, st)
	checkFixedRecall(t, st)
}

// The same results on a store whose vector index carries the tier and liveness
// columns (`memini migrate vec-metadata`).
func TestRecallEqualityFixedCorpusVecMetadata(t *testing.T) {
	st, err := sqlitevec.Open(t.Context(), filepath.Join(t.TempDir(), "eq.db"), recalltest.Dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recalltest.SeedFixed(t, st)
	if _, err := st.MigrateVecMetadata(t.Context(), true, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	checkFixedRecall(t, st)
}

func checkFixedRecall(t *testing.T, st *sqlitevec.Store) {
	t.Helper()
	got := recalltest.RunFixed(t, recalltest.NewService(st))
	for _, q := range recalltest.FixedQueries {
		if got[q.Name] != fixedRecallWant[q.Name] {
			t.Errorf("%s: got %q, want %q", q.Name, got[q.Name], fixedRecallWant[q.Name])
		}
	}
}
