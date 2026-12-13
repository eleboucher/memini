//go:build bench

package search

import (
	"time"

	"github.com/eleboucher/memini/internal/memory"
)

// RerankWeights is rank_weights.go's type plus the separable Recency and
// Importance terms the tuning bench sweeps (bench/recency.go). They add flat
// to the composite rather than scaling relevance.
type RerankWeights struct {
	Relevance, Recency, Importance, Quality float64
}

func (w RerankWeights) addSeparable(composite float64, m *memory.Memory, now time.Time) float64 {
	return composite + w.Recency*m.Recency(now) + w.Importance*m.EffectiveImportance()
}
