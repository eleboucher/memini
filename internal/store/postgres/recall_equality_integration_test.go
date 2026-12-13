//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// recallScratchStore opens a store in a fresh scratch database: the corpora use
// a different embedding width from the shared test database.
func recallScratchStore(tb testing.TB, name string) *postgres.Store {
	tb.Helper()
	dsn := os.Getenv("MEMINI_TEST_POSTGRES_DSN")
	if dsn == "" {
		tb.Skip("set MEMINI_TEST_POSTGRES_DSN to run Postgres integration tests")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		tb.Fatalf("this test needs a URL-form DSN to derive a scratch database, got %q", dsn)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		tb.Fatalf("connect: %v", err)
	}
	if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`); err != nil {
		tb.Fatalf("drop stale scratch database: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		tb.Fatalf("create scratch database: %v", err)
	}
	u.Path = "/" + name
	st, err := postgres.Open(ctx, u.String(), recalltest.Dims)
	if err != nil {
		tb.Fatalf("open: %v", err)
	}
	tb.Cleanup(func() {
		_ = st.Close()
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		_ = admin.Close(ctx)
	})
	return st
}

// TestRecallEqualityFixedCorpus is the Postgres twin of the sqlite test in
// internal/service: recall's result ids and order on the fixed corpus.
func TestRecallEqualityFixedCorpus(t *testing.T) {
	want := map[string]string{
		"deploy":       "m16 m01 m17 m22 m02 m04 m11 m10 m06 m12",
		"deploy-k3":    "m17 m22 m04",
		"postgres":     "m17 m06 m19 m15 m24 m05 m23 m12 m10 m04",
		"keyword-ties": "m16 m12 m06 m23 m05 m11 m15 m04 m01 m10",
		"durable-only": "m04 m17 m01 m06 m13 m23 m16 m19",
		"subtree":      "m18 m22 m21 m17 m24 m04 m15 m11 m01 m07",
		"explicit-ns":  "m20 m10 m22 m04 m06 m12 m05 m23 m01 m02",
		"superseded":   "m17 m01 m09 m22 m04 m11 m10 m02 m05 m12",
		"prompt":       "m17 m22 m04 m11 m01 m07 m10 m02 m15 m12",
	}
	st := recallScratchStore(t, "memini_test_recall_eq")
	recalltest.SeedFixed(t, st)
	got := recalltest.RunFixed(t, recalltest.NewService(st))
	for _, q := range recalltest.FixedQueries {
		if got[q.Name] != want[q.Name] {
			t.Errorf("%s: got %q, want %q", q.Name, got[q.Name], want[q.Name])
		}
	}
}

// BenchmarkRecall times one recall over a generated namespace of 10k and 100k
// rows. Seeding 100k rows takes minutes.
func BenchmarkRecall(b *testing.B) {
	for _, n := range []int{10_000, 100_000} {
		st := recallScratchStore(b, fmt.Sprintf("memini_bench_recall_%d", n))
		recalltest.SeedGenerated(b, st, "bench", n)
		b.Run(fmt.Sprintf("rows=%d", n), func(b *testing.B) {
			recalltest.BenchRecall(b, recalltest.NewService(st), "bench")
		})
	}
}
