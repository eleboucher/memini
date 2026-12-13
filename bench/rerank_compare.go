//go:build bench

package bench

import (
	"context"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

// RerankCompare isolates the effect of recency-aware re-ranking: it ingests ds
// (items carry source timestamps), then for each selected question scores the
// SAME fused candidate set two ways — pure RRF order vs the composite re-ranker
// using the question's reference time. Reports recall@1, recall@K, and MRR per
// category and overall, for both strategies. cats empty means all categories.
func RerankCompare(
	ctx context.Context, st store.Store, e embed.Embedder, ds *Dataset, cats []string, k int, queryPrefix string,
) ([]RerankResult, error) {
	if err := ingestTimed(ctx, st, e, ds.Items); err != nil {
		return nil, err
	}

	want := map[string]bool{}
	for _, c := range cats {
		want[c] = true
	}

	// Strategies to compare: pure RRF (relevance only) plus composite re-rankers
	// at increasing recency weight, to locate the weight at which recency stops
	// helping and starts burying correct-but-older memories.
	strategies := []struct {
		name     string
		w        search.RerankWeights
		temporal float64 // > 0: add a query-conditioned date-proximity boost (experiment #2)
	}{
		{"rrf", search.RerankWeights{Relevance: 1, Recency: 0, Importance: 0}, 0},
		{"recency0.05", search.RerankWeights{Relevance: 0.80, Recency: 0.05, Importance: 0.15}, 0},
		{"recency0.15", search.RerankWeights{Relevance: 0.75, Recency: 0.15, Importance: 0.10}, 0},
		{"recency0.25", search.RerankWeights{Relevance: 0.60, Recency: 0.25, Importance: 0.15}, 0},
		// Query-conditioned temporal targeting: parse a relative time phrase in
		// the query ("3 weeks ago"), compute target = now - offset, boost
		// candidates dated near it. Unlike recency (monotonic: recent = better),
		// this targets the *referenced* time, which is where temporal-reasoning
		// answers actually live.
		{"temporal0.40", search.RerankWeights{Relevance: 0.80, Recency: 0.05, Importance: 0.15}, 0.40},
	}
	// acc[strategy][category]
	accs := make([]map[string]*rerankAcc, len(strategies))
	for i := range accs {
		accs[i] = map[string]*rerankAcc{}
	}
	bump := func(m map[string]*rerankAcc, cat string) *rerankAcc {
		if m[cat] == nil {
			m[cat] = &rerankAcc{}
		}
		return m[cat]
	}

	// Mirror service.Recall's deep candidate pool per leg so the comparison
	// reflects what the composite re-ranker sees in production.
	fetch := service.RecallPoolSize(k)
	for _, q := range ds.Questions {
		if len(want) > 0 && !want[q.Category] {
			continue
		}
		qvec, err := embed.EmbedOne(ctx, e, queryPrefix+q.Query)
		if err != nil {
			return nil, err
		}
		vres, err := st.VectorSearch(ctx, q.Group, qvec, store.Filter{}, fetch)
		if err != nil {
			return nil, err
		}
		kres, err := st.KeywordSearch(ctx, q.Group, q.Query, store.Filter{}, fetch)
		if err != nil {
			return nil, err
		}

		fused := search.Fuse([][]store.Scored{vres, kres}, 0, search.DefaultRRFK)
		now := q.Now
		if now.IsZero() {
			now = rerankFallbackTime
		}
		for si, s := range strategies {
			var ranked []store.Scored
			if s.temporal > 0 {
				ranked = search.RerankTemporal(fused, q.Query, now, s.w, search.RegexAnchorExtractor{}, s.temporal)
			} else {
				ranked = search.RerankWith(fused, now, s.w)
			}
			for _, cat := range []string{q.Category, catAll} {
				score(bump(accs[si], cat), ranked, q.Gold, k)
			}
		}
	}

	var out []RerankResult
	for _, cat := range sortedKeys(accs[0]) {
		for si, s := range strategies {
			out = append(out, finalize(s.name, cat, accs[si][cat]))
		}
	}
	return out, nil
}
