//go:build bench

package service

import (
	"slices"

	"github.com/eleboucher/memini/internal/store"
)

// reserveGate holds the adaptive form of the reserve's relevance gate, a
// bench-only knob (bench/reserve_sweep_test.go). pct > 0 replaces the ratio
// bar with the pct-th percentile of the original window's scores; 0 keeps the
// ratio gate.
type reserveGate struct{ pct float64 }

// WithReserveGatePercentile (pct > 0) switches the reserve's relevance gate to
// the adaptive form: a durable takes a reserved slot only when its composite
// score reaches the pct-th percentile of the window's own scores, so the bar
// derives from the pool's score distribution instead of a fixed ratio. 0 keeps
// the ratio gate. Bench builds only.
func WithReserveGatePercentile(pct float64) Option {
	return func(s *Service) { s.reserveGate = reserveGate{pct: pct} }
}

// bar is the promotion bar: the percentile of ranked[:limit]'s scores when the
// adaptive gate is on, else ratioBar. reserveDurableTiers never reorders
// ranked, so the window is the original one on every eviction.
func (g reserveGate) bar(ranked []store.Scored, limit int, ratioBar float64) float64 {
	if g.pct <= 0 {
		return ratioBar
	}
	window := make([]float64, limit)
	for i := range limit {
		window[i] = ranked[i].Score
	}
	return percentile(window, g.pct)
}

// percentile returns the p-th percentile (0 < p <= 100) of scores by linear
// interpolation over the sorted values. scores is not mutated.
func percentile(scores []float64, p float64) float64 {
	sorted := slices.Clone(scores)
	slices.Sort(sorted)
	if p >= 100 || len(sorted) == 1 {
		return sorted[len(sorted)-1]
	}
	pos := p / 100 * float64(len(sorted)-1)
	lo := int(pos)
	frac := pos - float64(lo)
	return sorted[lo] + frac*(sorted[lo+1]-sorted[lo])
}
