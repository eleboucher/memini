//go:build bench

package bench_test

import (
	"context"
	"os"
	"testing"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/embed/embedtest"
)

// TestPostgresSystem runs the offline sample through the Postgres+VectorChord
// backend, the arm every published number lacks. Set MEMINI_TEST_POSTGRES_DSN
// (the same variable the store integration tests use) to enable it.
func TestPostgresSystem(t *testing.T) {
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set MEMINI_TEST_POSTGRES_DSN to run the Postgres bench arm")
	}
	ctx := context.Background()
	ds, err := bench.Sample()
	if err != nil {
		t.Fatalf("sample: %v", err)
	}

	const dims = 256
	st, cleanup, err := bench.OpenPostgres(ctx, dsn, dims)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(cleanup)

	for _, sys := range bench.MeminiSystems(st, embedtest.New(dims), 4, "", 0.5, 0, 0, bench.IngestUpsert, nil) {
		rs, err := bench.Run(ctx, sys, ds, []int{3})
		if err != nil {
			t.Fatalf("run %s: %v", sys.Name(), err)
		}
		t.Logf("fake-embedder smoke, not a measurement: %s recall@3 %.2f", sys.Name(), rs[0].RecallAtK)
		if rs[0].RecallAtK == 0 {
			t.Errorf("%s recall@3 is 0 on the sample over Postgres", sys.Name())
		}
	}
}
