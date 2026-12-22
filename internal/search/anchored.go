package search

import (
	"sort"
	"strings"

	"github.com/eleboucher/memini/internal/store"
)

// KeywordOnlyMinCoverage is the share of the query's content terms a hit with
// no vector score must contain to be kept by FuseAnchored. Half the terms is a
// reasoned starting point, not a benchmarked value.
const KeywordOnlyMinCoverage = 0.5

// FuseAnchored fuses one vector list and one keyword list into a single
// best-first ranking whose scores mean the same thing whatever else is in the
// pool, unlike FuseScores, which stretches each list between its own minimum
// and maximum.
//
// The vector leg is placed on a fixed scale: floor (the semantic floor, the
// weakest raw score recall accepts) maps to 0 and a raw score of 1 (an exact
// match) to 1. The keyword leg has no absolute scale of its own (BM25 and
// ts_rank are unbounded and corpus-dependent), so it is the hit's score as a
// share of the best keyword score, scaled by Coverage of the query's content
// terms: a hit sharing one word of a long query stays small even when it is the
// only hit. The fused score is alpha*vector + (1-alpha)*keyword, in [0,1].
//
// A hit with no vector score is dropped unless its coverage reaches
// KeywordOnlyMinCoverage. Both lists may hold hits from several namespaces; a
// memory listed twice in a leg counts once, at its best score. Ties keep
// first-seen order (vector list first).
func FuseAnchored(vector, keyword []store.Scored, query string, alpha, floor float64) []store.Scored {
	type agg struct {
		hit     store.Scored
		vec, kw float64
	}
	byID := make(map[string]*agg, len(vector)+len(keyword))
	var order []string
	get := func(sc store.Scored) *agg {
		a, ok := byID[sc.Memory.ID]
		if !ok {
			a = &agg{hit: sc}
			byID[sc.Memory.ID] = a
			order = append(order, sc.Memory.ID)
		} else {
			if a.hit.MatchedChunk == "" {
				a.hit.MatchedChunk = sc.MatchedChunk
			}
			if a.hit.RawScore == 0 {
				a.hit.RawScore = sc.RawScore
			}
		}
		return a
	}

	for _, sc := range vector {
		a := get(sc)
		a.vec = max(a.vec, anchorVector(sc.Score, floor))
	}

	_, best := scoreRange(keyword)
	terms := QueryTerms(ContentTerms(Terms(query))) // the terms the stores searched for
	for _, sc := range keyword {
		m := sc.Memory
		coverage := Coverage(terms, m.Content+" "+m.Summary+" "+strings.Join(m.Tags, " "))
		if _, hasVector := byID[m.ID]; !hasVector && coverage < KeywordOnlyMinCoverage {
			continue
		}
		share := 1.0
		if best > 0 {
			share = min(max(sc.Score/best, 0), 1)
		}
		a := get(sc)
		a.kw = max(a.kw, share*coverage)
	}

	fused := make([]store.Scored, 0, len(order))
	for _, id := range order {
		a := byID[id]
		fused = append(fused, a.hit.WithScore(alpha*a.vec+(1-alpha)*a.kw))
	}
	sort.SliceStable(fused, func(i, j int) bool { return fused[i].Score > fused[j].Score })
	return fused
}

// anchorVector maps a raw vector score onto [0,1] with floor at 0 and 1 at 1.
// A floor of 0 leaves the raw score as it is; a floor of 1 or more leaves no
// range to scale, so only a score that reaches it counts.
func anchorVector(raw, floor float64) float64 {
	if floor >= 1 {
		if raw >= floor {
			return 1
		}
		return 0
	}
	floor = max(floor, 0)
	return min(max((raw-floor)/(1-floor), 0), 1)
}
