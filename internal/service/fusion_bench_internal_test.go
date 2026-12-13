//go:build bench

package service

import (
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func fusionHit(id string, score float64) store.Scored {
	return store.Scored{Memory: &memory.Memory{ID: id}, Score: score}
}

func TestNegativeScoreFusionSelectsRankFusion(t *testing.T) {
	s := &Service{}
	WithScoreFusion(-1)(s)
	if !s.rankFusion() {
		t.Fatal("a negative alpha should select rank fusion in bench builds")
	}
	// RRF ignores score magnitudes: "a" leads both lists by rank, though "b"
	// carries the larger raw score in the second.
	got := s.fuseLists([][]store.Scored{
		{fusionHit("a", 0.2), fusionHit("b", 0.1)},
		{fusionHit("a", 0.3), fusionHit("b", 0.29)},
	}, nil)
	if len(got) != 2 || got[0].Memory.ID != "a" || got[0].Score >= 1 {
		t.Fatalf("want RRF order a,b with rank scores, got %+v", got)
	}
	// The fused-score floor does not apply to rank scores.
	if kept := applyRecallScoreFloor(got, s.rankFusion(), 0.9, 0); len(kept) != 2 {
		t.Fatalf("floor applied under rank fusion: kept %d of 2", len(kept))
	}
}
