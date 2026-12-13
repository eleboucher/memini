package service

import (
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func mmrHit(id string, score float64, vec ...float32) mmrCand {
	return mmrCand{r: store.Scored{Memory: &memory.Memory{ID: id}, Score: score}, vec: vec}
}

func mmrIDs(cs []mmrCand) string {
	out := ""
	for _, c := range cs {
		out += c.r.Memory.ID
	}
	return out
}

func TestMMROrderPromotesDissimilarResult(t *testing.T) {
	cands := []mmrCand{
		mmrHit("a", 1.0, 1, 0),
		mmrHit("b", 0.95, 1, 0), // same direction as a
		mmrHit("c", 0.9, 0, 1),
	}
	if got := mmrIDs(mmrOrder(cands, 0.5)); got != "acb" {
		t.Fatalf("lambda 0.5: got %q, want acb", got)
	}
	if got := mmrIDs(mmrOrder(cands, 1)); got != "abc" {
		t.Fatalf("lambda 1 is relevance order: got %q, want abc", got)
	}
}
