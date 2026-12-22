package service

import (
	"slices"

	"github.com/eleboucher/memini/internal/contradict"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// WithNewerFirst makes recall place a memory that reports a change ahead of the
// older one it changes (see contradict.Fact), when it returns both. Similarity
// ranks the two about equally, so the outdated one is on top as often as not.
func WithNewerFirst(on bool) Option { return func(s *Service) { s.newerFirst = on } }

// orderNewerFirst applies WithNewerFirst to results. Membership and scores are
// unchanged; a memory moves up to just above the highest-ranked one it
// replaces. A less trusted memory, such as a captured turn against a fact the
// agent wrote, never moves above a more trusted one.
func (s *Service) orderNewerFirst(results []store.Scored) []store.Scored {
	if !s.newerFirst || len(results) < 2 {
		return results
	}
	facts := make(map[*memory.Memory]contradict.Fact, len(results))
	for _, r := range results {
		facts[r.Memory] = contradict.NewFact(r.Memory.Content)
	}
	out := slices.Clone(results)
	for i, r := range out {
		m := r.Memory
		j := slices.IndexFunc(out[:i], func(above store.Scored) bool {
			old := above.Memory
			return m.CreatedAt.After(old.CreatedAt) &&
				m.EffectiveAuthorship().Rank() >= old.EffectiveAuthorship().Rank() &&
				facts[m].Replaces(facts[old])
		})
		if j >= 0 {
			copy(out[j+1:i+1], out[j:i])
			out[j] = r
		}
	}
	return out
}
