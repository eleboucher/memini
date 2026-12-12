package search

import (
	"sort"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// RerankWeights weights the composite ranking signals. Relevance (query
// similarity) dominates; the rest are secondary. Quality folds salience
// (tier+importance), corroboration (confidence), reinforcement (access) and
// recency into one number (Memory.Quality), and is the production secondary
// signal; Recency/Importance are retained as separable terms for the tuning
// bench. Weights need not sum to 1 — only relative ordering matters.
//
// The quality term is relevance-modulated (it scales the candidate's own
// relevance rather than adding a flat bonus), like the temporal boost: an
// off-topic memory has little score to amplify, so tier salience reorders
// comparably-relevant candidates without lifting irrelevant durables into
// low-signal windows.
type RerankWeights struct {
	Relevance, Recency, Importance, Quality float64
}

// DefaultRerankWeights is the production composite: relevance plus a single
// normalized quality term. On a freshly-ingested, single-tier corpus every
// memory has equal salience/confidence/access and uniform recency, so the
// quality term is constant and ranking reduces to relevance order — the
// benchmarked behavior is preserved. In real, multi-tier use a corroborated,
// frequently-recalled durable fact outranks an equally-relevant one-off
// observation, so low-value bulk memories sink by construction.
var DefaultRerankWeights = RerankWeights{Relevance: 0.80, Quality: 0.20}

// Rerank re-scores a fused result list with the default composite weights.
func Rerank(results []store.Scored, now time.Time) []store.Scored {
	return RerankWith(results, now, DefaultRerankWeights)
}

// RerankWith re-scores a fused result list with a composite of normalized
// relevance, access recency, and effective importance, then returns it
// best-first (the assessed value when the LLM set one, else stored importance).
// The input Score is treated as the relevance signal (e.g. an RRF score) and is
// normalized by the maximum in the set so it mixes sanely with the [0,1]
// recency/importance factors. Order is stable for equal composite scores.
func RerankWith(results []store.Scored, now time.Time, w RerankWeights) []store.Scored {
	return rerank(results, now, w, false)
}

// RerankAnchored is Rerank for scores that are already absolute (FuseAnchored):
// the input Score, clamped to [0,1], is the relevance as it stands rather than
// its ratio to the best score in the set, so a weak hit stays weak even when it
// is the only one.
func RerankAnchored(results []store.Scored, now time.Time) []store.Scored {
	return rerank(results, now, DefaultRerankWeights, true)
}

func rerank(results []store.Scored, now time.Time, w RerankWeights, absolute bool) []store.Scored {
	if len(results) == 0 {
		return results
	}

	maxRel := 0.0
	maxQuality := 0.0
	qualities := make([]float64, len(results))
	for i, r := range results {
		if r.Score > maxRel {
			maxRel = r.Score
		}
		qualities[i] = r.Memory.Quality(now)
		if qualities[i] > maxQuality {
			maxQuality = qualities[i]
		}
	}

	type ranked struct {
		sc    store.Scored
		score float64
		pos   int
	}
	out := make([]ranked, len(results))
	for i, r := range results {
		relevance := 0.0
		if absolute {
			relevance = min(max(r.Score, 0), 1)
		} else if maxRel > 0 {
			relevance = r.Score / maxRel
		}
		recency := r.Memory.Recency(now)
		importance := r.Memory.EffectiveImportance()
		quality := 0.0
		if maxQuality > 0 {
			quality = qualities[i] / maxQuality
		}
		composite := relevance*(w.Relevance+w.Quality*quality) +
			w.Recency*recency + w.Importance*importance
		out[i] = ranked{sc: r.WithScore(composite), score: composite, pos: i}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].pos < out[j].pos
	})

	reranked := make([]store.Scored, len(out))
	for i, r := range out {
		reranked[i] = r.sc
	}
	return reranked
}

// Dedup drops results whose normalized content matches an earlier (higher-ranked)
// result, keeping the first occurrence. It preserves order and returns at most
// limit results (limit <= 0 means no cap).
func Dedup(results []store.Scored, limit int) []store.Scored {
	seen := make(map[string]struct{}, len(results))
	out := make([]store.Scored, 0, len(results))
	for _, r := range results {
		key := memory.NormalizeContent(r.Memory.Content)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}
