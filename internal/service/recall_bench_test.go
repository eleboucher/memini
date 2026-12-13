package service_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// BenchmarkRecall times one recall over a generated namespace of 10k and 100k
// rows. Seeding 100k rows takes minutes.
func BenchmarkRecall(b *testing.B) {
	for _, n := range []int{10_000, 100_000} {
		st, err := sqlitevec.Open(b.Context(), filepath.Join(b.TempDir(), "bench.db"), recalltest.Dims)
		if err != nil {
			b.Fatalf("open: %v", err)
		}
		b.Cleanup(func() { _ = st.Close() })
		recalltest.SeedGenerated(b, st, "bench", n)
		b.Run(fmt.Sprintf("rows=%d", n), func(b *testing.B) {
			recalltest.BenchRecall(b, recalltest.NewService(st), "bench")
		})
	}
}
