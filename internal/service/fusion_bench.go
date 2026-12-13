//go:build bench

package service

import (
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/store"
)

// WithScoreFusion sets the hybrid fusion weight: the vector leg by alpha and
// the keyword leg by 1-alpha. A negative alpha selects rank fusion (RRF), a
// bench-only mode cmd/bench reaches with -fusion < 0.
func WithScoreFusion(alpha float64) Option { return func(s *Service) { s.scoreFusionAlpha = alpha } }

// rankFusion reports whether recall fuses by rank (RRF) instead of score. RRF
// skips the anchored mode and the fused-score floors: its scores are not on
// the [0,1] scale they are calibrated against.
func (s *Service) rankFusion() bool { return s.scoreFusionAlpha < 0 }

// fuseLists merges best-first lists: RRF under rankFusion, else convex score
// fusion with weights (nil weighs the lists equally).
func (s *Service) fuseLists(lists [][]store.Scored, weights []float64) []store.Scored {
	if s.rankFusion() {
		return search.Fuse(lists, 0, search.DefaultRRFK)
	}
	return search.FuseScores(lists, weights, 0)
}
