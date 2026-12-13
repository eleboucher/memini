package service

import (
	"context"
	"log/slog"
	"math"

	"github.com/eleboucher/memini/internal/store"
)

// WithMMR re-orders recall's final window by maximal marginal relevance:
// each next slot goes to the result maximising
// lambda*relevance - (1-lambda)*(highest cosine similarity to a result already
// placed), with relevance the result's score over the window's best. lambda <= 0
// (the default) leaves the order alone. Experimental and unmeasured.
func WithMMR(lambda float64) Option { return func(s *Service) { s.mmrLambda = lambda } }

// diversify applies WithMMR to results. Membership and scores are unchanged;
// only the order moves. Results without a stored vector keep their positions
// and the others are re-ordered among the remaining slots. A failed vector
// read keeps the original order.
func (s *Service) diversify(ctx context.Context, results []store.Scored) []store.Scored {
	if s.mmrLambda <= 0 || len(results) < 3 {
		return results
	}
	byNS := map[string][]string{}
	for _, r := range results {
		byNS[r.Memory.Namespace] = append(byNS[r.Memory.Namespace], r.Memory.ID)
	}
	vecs := map[[2]string][]float32{}
	for ns, ids := range byNS {
		got, err := s.store.GetEmbeddings(ctx, ns, ids)
		if err != nil {
			slog.WarnContext(ctx, "recall: mmr skipped, reading stored vectors failed", "namespace", ns, "err", err)
			return results
		}
		for id, v := range got {
			vecs[[2]string{ns, id}] = v
		}
	}
	var slots []int
	var cands []mmrCand
	for i, r := range results {
		if v := vecs[[2]string{r.Memory.Namespace, r.Memory.ID}]; len(v) > 0 {
			slots = append(slots, i)
			cands = append(cands, mmrCand{r: r, vec: v})
		}
	}
	out := append([]store.Scored(nil), results...)
	for i, c := range mmrOrder(cands, s.mmrLambda) {
		out[slots[i]] = c.r
	}
	return out
}

type mmrCand struct {
	r   store.Scored
	vec []float32
}

// mmrOrder returns cands in MMR order. cands arrive best-first, so the first
// pick is always the top result and ties keep the incoming order.
func mmrOrder(cands []mmrCand, lambda float64) []mmrCand {
	if len(cands) < 3 {
		return cands
	}
	maxScore := 0.0
	for _, c := range cands {
		maxScore = max(maxScore, c.r.Score)
	}
	maxSim := make([]float64, len(cands))
	for i := range maxSim {
		maxSim[i] = math.Inf(-1)
	}
	used := make([]bool, len(cands))
	out := make([]mmrCand, 0, len(cands))
	for len(out) < len(cands) {
		best, bestVal := -1, math.Inf(-1)
		for i, c := range cands {
			if used[i] {
				continue
			}
			rel := 0.0
			if maxScore > 0 {
				rel = c.r.Score / maxScore
			}
			val := rel
			if len(out) > 0 {
				val = lambda*rel - (1-lambda)*maxSim[i]
			}
			if val > bestVal {
				best, bestVal = i, val
			}
		}
		used[best] = true
		out = append(out, cands[best])
		for i, c := range cands {
			if !used[i] {
				maxSim[i] = max(maxSim[i], cosine(c.vec, cands[best].vec))
			}
		}
	}
	return out
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}
