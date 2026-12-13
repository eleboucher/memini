//go:build !bench

package service

import (
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/store"
)

// WithScoreFusion sets the hybrid fusion weight: the vector leg by alpha and
// the keyword leg by 1-alpha. alpha is clamped to [0,1]. The package default is
// DefaultFusionAlpha. Bench builds also take a negative alpha for rank fusion
// (fusion_bench.go).
func WithScoreFusion(alpha float64) Option {
	return func(s *Service) { s.scoreFusionAlpha = min(max(alpha, 0), 1) }
}

// rankFusion is false outside bench builds: recall always fuses by score.
func (*Service) rankFusion() bool { return false }

// fuseLists merges best-first lists by convex score fusion; nil weights weigh
// the lists equally.
func (*Service) fuseLists(lists [][]store.Scored, weights []float64) []store.Scored {
	return search.FuseScores(lists, weights, 0)
}
