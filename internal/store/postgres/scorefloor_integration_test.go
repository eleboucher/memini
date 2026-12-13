//go:build integration

package postgres_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// Opposite unit vectors are the farthest unit-norm embeddings can be, and
// Postgres scores them at service.ConsolidateScoreFloor, as sqlite does. The
// consolidation gate documentation rests on that number.
func TestVectorScoreFloorForUnitNormEmbeddings(t *testing.T) {
	dsn := scratchDSN(t, "memini_test_score_floor")
	ctx := context.Background()
	st, err := postgres.Open(ctx, dsn, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = st.Close() }()
	now := time.Now().UTC()
	unit := func(sign float32) []float32 { return []float32{sign, 0, 0, 0, 0, 0, 0, 0} }
	for id, v := range map[string][]float32{"same": unit(1), "opposite": unit(-1)} {
		if err := st.Upsert(ctx, &memory.Memory{
			ID: id, Namespace: "floor", Tier: memory.TierSemantic, Content: "fact " + id,
			CreatedAt: now, UpdatedAt: now, LastAccessedAt: now, Embedding: v,
		}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	got, err := st.VectorSearch(ctx, "floor", unit(1), store.Filter{Now: now}, 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("vector search: %v, %d hits", err, len(got))
	}
	if got[1].Memory.ID != "opposite" || math.Abs(got[1].Score-service.ConsolidateScoreFloor) > 1e-6 {
		t.Fatalf("farthest hit = %s at %v, want opposite at %v", got[1].Memory.ID, got[1].Score, service.ConsolidateScoreFloor)
	}
}
