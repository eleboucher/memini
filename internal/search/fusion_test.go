package search

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestFuseScoresMagnitudeBeatsRank(t *testing.T) {
	// "a" is the runaway leader of the vector leg (1.0 vs 0.2) and mid-pack in
	// keyword; "b" is rank-2 in both legs but far behind by score. Rank fusion
	// would reward "b" for its two rank-2 finishes; score fusion keeps magnitude,
	// so "a"'s dominance carries it ahead.
	vector := []store.Scored{sc("a", 1.0), sc("b", 0.2), sc("c", 0.0)}
	keyword := []store.Scored{sc("d", 1.0), sc("a", 0.85), sc("b", 0.8)}

	got := FuseScores([][]store.Scored{vector, keyword}, []float64{0.5, 0.5}, 10)
	// a: 0.5*1.0 + 0.5*(0.85-0.8)/(1.0-0.8)=0.5+0.125=0.625
	// b: 0.5*(0.2-0.0)/1.0 + 0.5*0.0 = 0.10
	if got[0].Memory.ID != "a" {
		t.Fatalf("expected 'a' first (dominant magnitude), got %q (order %v)", got[0].Memory.ID, order(got))
	}
}

func TestFuseScoresNormalizesPerLeg(t *testing.T) {
	// Legs on wildly different scales (BM25-like vs cosine-like) must be
	// comparable after min-max normalization: the per-leg best both map to 1.
	vector := []store.Scored{sc("a", 0.9), sc("b", 0.1)}
	keyword := []store.Scored{sc("b", 80), sc("a", 10)}

	got := FuseScores([][]store.Scored{vector, keyword}, []float64{0.5, 0.5}, 10)
	// a: 0.5*1 + 0.5*0 = 0.5 ; b: 0.5*0 + 0.5*1 = 0.5 — a tie, first-seen wins.
	if len(got) != 2 {
		t.Fatalf("expected 2 unique, got %v", order(got))
	}
	for _, r := range got {
		if r.Score < 0.49 || r.Score > 0.51 {
			t.Fatalf("normalized tie expected ~0.5, got %v for %q", r.Score, r.Memory.ID)
		}
	}
}

func TestFuseScoresWeightingFavorsLeg(t *testing.T) {
	// With alpha=0.9 the vector leg dominates: its top should win even when the
	// keyword leg disagrees.
	vector := []store.Scored{sc("v", 1.0), sc("k", 0.0)}
	keyword := []store.Scored{sc("k", 1.0), sc("v", 0.0)}

	got := FuseScores([][]store.Scored{vector, keyword}, []float64{0.9, 0.1}, 10)
	if got[0].Memory.ID != "v" {
		t.Fatalf("alpha=0.9 should favor vector leg, got %q", got[0].Memory.ID)
	}
}

func TestFuseScoresKeepsMatchedChunkFromFirstLeg(t *testing.T) {
	// The chunk-carrying (vector) leg is fused first, so its struct is the one
	// retained per ID; MatchedChunk must ride through to the reranker.
	vector := []store.Scored{scChunk("a", 1.0, "the matched passage"), sc("b", 0.5)}
	keyword := []store.Scored{sc("a", 0.9), sc("b", 0.8)}

	got := FuseScores([][]store.Scored{vector, keyword}, []float64{0.5, 0.5}, 10)
	if c := chunkOf(got, "a"); c != "the matched passage" {
		t.Fatalf("MatchedChunk dropped when its leg is fused first, got %q", c)
	}
}

func TestFuseScoresBackfillsMatchedChunkFromLaterLeg(t *testing.T) {
	// Same fusion with the legs swapped: the chunk-less keyword struct is
	// first-seen, so MatchedChunk must be backfilled from the vector leg —
	// survival cannot depend on argument order.
	keyword := []store.Scored{sc("a", 0.9), sc("b", 0.8)}
	vector := []store.Scored{scChunk("a", 1.0, "the matched passage"), sc("b", 0.5)}

	got := FuseScores([][]store.Scored{keyword, vector}, []float64{0.5, 0.5}, 10)
	if c := chunkOf(got, "a"); c != "the matched passage" {
		t.Fatalf("MatchedChunk not backfilled from the later leg, got %q", c)
	}
}

func TestFuseScoresEqualLegCollapsesToWeight(t *testing.T) {
	// A leg whose scores are all equal has zero span; every entry normalizes to
	// 1 (equally strong) rather than dividing by zero.
	flat := []store.Scored{sc("a", 7), sc("b", 7)}
	got := FuseScores([][]store.Scored{flat}, []float64{1}, 10)
	if len(got) != 2 || got[0].Score != 1 || got[1].Score != 1 {
		t.Fatalf("equal-score leg should map all to 1, got %v / scores %v,%v", order(got), got[0].Score, got[1].Score)
	}
}

func TestFusionKeepsRawScoreFromEitherLeg(t *testing.T) {
	vec := sc("a", 0.7)
	vec.RawScore = 0.7
	keyword := []store.Scored{sc("a", 3)}
	vector := []store.Scored{vec}

	for name, got := range map[string][]store.Scored{
		"score fusion, keyword leg first": FuseScores([][]store.Scored{keyword, vector}, nil, 0),
		"rrf, keyword leg first":          Fuse([][]store.Scored{keyword, vector}, 0, 0),
	} {
		if len(got) != 1 || got[0].RawScore != 0.7 {
			t.Errorf("%s: raw score %v, want 0.7", name, got[0].RawScore)
		}
	}
}

func TestFuseAnchoredScoresAgainstFixedAnchors(t *testing.T) {
	strong, marginal := sc("strong", 0.73), sc("marginal", 0.47)
	got := FuseAnchored([]store.Scored{marginal}, nil, "anything", 0.5, 0.46)
	// (0.47-0.46)/(1-0.46) = 0.0185, x0.5.
	if len(got) != 1 || got[0].Score > 0.01 {
		t.Fatalf("a lone marginal hit scored %v, want it near 0", got[0].Score)
	}
	got = FuseAnchored([]store.Scored{strong, marginal}, nil, "anything", 0.5, 0.46)
	if want := 0.5 * (0.73 - 0.46) / 0.54; got[0].Memory.ID != "strong" || !approx(got[0].Score, want) {
		t.Fatalf("strong hit: got %q at %v, want %v", got[0].Memory.ID, got[0].Score, want)
	}
}

func TestFuseAnchoredAnchorEdges(t *testing.T) {
	for _, c := range []struct{ raw, floor, want float64 }{
		{0.6, 0, 0.6},  // no floor: the raw score is the scale
		{0.3, 0.46, 0}, // below the floor clamps to 0
		{1.2, 0.46, 1}, // above a perfect match clamps to 1
		{0.9, 1, 0},    // a floor of 1 leaves no range
		{1, 1, 1},
	} {
		if got := anchorVector(c.raw, c.floor); !approx(got, c.want) {
			t.Errorf("anchorVector(%v, %v) = %v, want %v", c.raw, c.floor, got, c.want)
		}
	}
}

func TestFuseAnchoredKeywordLeg(t *testing.T) {
	text := func(id, content string, score float64) store.Scored {
		s := sc(id, score)
		s.Memory.Content = content
		return s
	}
	keyword := []store.Scored{
		text("full", "deploy the billing service with helm", 8),
		text("half", "billing invoices are deployed monthly", 4),
		text("incidental", "the service desk closes at five", 6),
	}
	got := FuseAnchored(nil, keyword, "how to deploy the billing service with helm", 0.5, 0.46)
	// Content terms: deploy billing service helm. "incidental" covers 1 of 4 and
	// has no vector score, so it is gated out; "half" covers deploy(ed)+billing.
	if order(got)[0] != "full" || len(got) != 2 || got[1].Memory.ID != "half" {
		t.Fatalf("got %v, want [full half]", order(got))
	}
	if !approx(got[0].Score, 0.5) || !approx(got[1].Score, 0.5*0.5*0.5) {
		t.Fatalf("scores %v and %v, want 0.5 and 0.125", got[0].Score, got[1].Score)
	}

	// The same incidental match is kept when the vector leg vouches for it, and
	// a memory listed twice in a leg counts once at its best score.
	vector := []store.Scored{sc("incidental", 0.73), sc("incidental", 0.5)}
	got = FuseAnchored(vector, keyword, "how to deploy the billing service with helm", 0.5, 0.46)
	var inc store.Scored
	for _, r := range got {
		if r.Memory.ID == "incidental" {
			inc = r
		}
	}
	if want := 0.5*(0.73-0.46)/0.54 + 0.5*(6.0/8)*0.25; len(got) != 3 || !approx(inc.Score, want) {
		t.Fatalf("incidental scored %v among %d results, want %v among 3", inc.Score, len(got), want)
	}
}

func approx(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }

// The stores search for a bounded set of distinct terms, so coverage counts the
// same set: terms past the cap or repeated must not push a real match below
// KeywordOnlyMinCoverage.
func TestFuseAnchoredCoverageUsesTheSearchedTerms(t *testing.T) {
	words := make([]string, 3*maxQueryTerms)
	for i := range words {
		words[i] = fmt.Sprintf("w%d", i)
	}
	hit := store.Scored{Memory: &memory.Memory{ID: "a", Content: strings.Join(words[:maxQueryTerms], " ")}, Score: 1}
	if got := FuseAnchored(nil, []store.Scored{hit}, strings.Join(words, " "), 0.5, 0); len(got) != 1 {
		t.Fatalf("a hit holding every searched term was dropped: %v", got)
	}
}
