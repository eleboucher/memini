//go:build !bench

package search

import (
	"time"

	"github.com/eleboucher/memini/internal/memory"
)

// RerankWeights weights the composite ranking signals. Relevance (query
// similarity) dominates; Quality is the secondary signal: it folds salience
// (tier+importance), corroboration (confidence), reinforcement (access) and
// recency into one number (Memory.Quality). Weights need not sum to 1 — only
// relative ordering matters. Bench builds add separable Recency/Importance
// terms (rank_weights_bench.go).
//
// The quality term is relevance-modulated (it scales the candidate's own
// relevance rather than adding a flat bonus), like the temporal boost: an
// off-topic memory has little score to amplify, so tier salience reorders
// comparably-relevant candidates without lifting irrelevant durables into
// low-signal windows.
type RerankWeights struct {
	Relevance, Quality float64
}

func (RerankWeights) addSeparable(composite float64, _ *memory.Memory, _ time.Time) float64 {
	return composite
}
