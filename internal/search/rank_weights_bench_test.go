//go:build bench

package search

import (
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/store"
)

func TestRerankWithSeparableRecencyLiftsFreshMemory(t *testing.T) {
	now := time.Now().UTC()
	in := []store.Scored{
		scored("stale", "older", 1.00, 0.5, now.Add(-60*24*time.Hour)),
		scored("fresh", "newer", 0.90, 0.5, now),
	}
	if out := RerankWith(in, now, RerankWeights{Relevance: 1}); out[0].Memory.ID != "stale" {
		t.Fatalf("relevance only: got %s first, want stale", out[0].Memory.ID)
	}
	if out := RerankWith(in, now, RerankWeights{Relevance: 0.6, Recency: 0.4}); out[0].Memory.ID != "fresh" {
		t.Fatalf("with a recency term: got %s first, want fresh", out[0].Memory.ID)
	}
}

func TestRerankWithSeparableImportanceBreaksRelevanceTie(t *testing.T) {
	now := time.Now().UTC()
	in := []store.Scored{
		scored("low", "a", 0.8, 0.1, now),
		scored("high", "b", 0.8, 0.9, now),
	}
	if out := RerankWith(in, now, RerankWeights{Relevance: 1, Importance: 0.2}); out[0].Memory.ID != "high" {
		t.Fatalf("got %s first, want high", out[0].Memory.ID)
	}
}
