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

func TestMMROrderKeepsRankOrderThatIsNotScoreOrder(t *testing.T) {
	// The durable reserve can rank a 0.72 durable above a 0.8 episodic.
	cands := []mmrCand{
		mmrHit("a", 0.9, 1, 0, 0),
		mmrHit("b", 0.72, 0, 1, 0),
		mmrHit("c", 0.8, 0, 0, 1),
		mmrHit("d", 0.95, 1, 1, 0),
	}
	if got := mmrIDs(mmrOrder(cands, 1)); got != "abcd" {
		t.Fatalf("lambda 1 must keep the incoming order: got %q", got)
	}
	if got := mmrIDs(mmrOrder(cands, 0.5)); got[0] != 'a' {
		t.Fatalf("the top-ranked result must stay first: got %q", got)
	}
}
