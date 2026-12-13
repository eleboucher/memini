package maintenance

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// PinnedTag marks a memory as pinned: exempt from retro-tiering demotion and
// always surfaced in a session briefing.
const PinnedTag = "pinned"

// HandoffTag marks a memory as a session handoff: the full fresh-session
// prompt a previous session wrote for the next one. Like a pin it is exempt
// from retro-tiering demotion, but it is otherwise the opposite of a pin — it
// is held OUT of recall and out of the briefing's content sections, and only a
// one-line pointer to it is injected, because the content is a 100-300 line
// prompt meant to be pulled deliberately, never sprayed into every session.
const HandoffTag = "handoff"

// demoteConfidenceFloor is the corroboration below which an old, unused durable
// memory is demoted. Memories without tracked confidence (legacy rows, and any
// short-term memory) report 1.0, so they are always above the floor and never
// demoted on this account — only uncorroborated, never-recalled facts fall.
const demoteConfidenceFloor = memory.ConfidenceDemoteFloor

// longTermTiers are the durable tiers eligible for demotion.
var longTermTiers = []memory.Tier{memory.TierSemantic, memory.TierProcedural}

// DemoteStale demotes durable (semantic/procedural) memories that have never
// been recalled (AccessCount 0), were last updated before olderThan, and are
// neither highly important (>= 0.75) nor pinned, down to the episodic tier —
// giving them the episodic TTL. Unused "durable" debris (e.g. a low-quality bulk
// import, or a default-importance fact that proved useless) then ages out on its
// own, while anything recalled even once is reinforced and kept. The mirror
// image of promotion. Returns the count demoted. report, when non-nil, is
// called once per demoted memory with the tier it was demoted FROM — the
// sweeper wires it to the memini_demoted_total counter so demotion volume is
// observable rather than log-only.
func DemoteStale(ctx context.Context, st store.Store, olderThan, now time.Time, report func(fromTier string)) (int, error) {
	exp := now.Add(memory.TierEpisodic.DefaultTTL())
	total := 0
	// The store narrows the scan to the few candidates (durable, never
	// recalled, below the importance ceiling, confidence tracked, old enough);
	// the checks below stay as the exact rule.
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		mems, err := st.ListDemotable(ctx, olderThan, now, after, pageSize)
		if err != nil {
			return total, err
		}
		if len(mems) == 0 {
			return total, nil
		}
		after = mems[len(mems)-1].ID
		for _, m := range mems {
			if !demotable(m, olderThan, now) {
				continue
			}
			// Decide again on the current row: it may have been recalled,
			// pinned, retiered, superseded, closed or removed since the page
			// was read.
			cur, err := recheck(ctx, st, m.Namespace, m.ID)
			if err != nil {
				return total, err
			}
			if cur == nil || !slices.Contains(longTermTiers, cur.Tier) || cur.SupersededBy != nil ||
				cur.Expired(now) || !demotable(cur, olderThan, now) {
				continue
			}
			if err := st.Retier(ctx, m.Namespace, m.ID, memory.TierEpisodic, &exp); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				return total, err
			}
			if report != nil {
				report(string(cur.Tier))
			}
			total++
		}
	}
}

// demotable reports whether m meets the demotion predicate: never recalled, not
// marked important, last updated before olderThan, below the confidence floor,
// and neither pinned nor a handoff.
func demotable(m *memory.Memory, olderThan, now time.Time) bool {
	// Anything ever recalled, marked important, explicitly trusted
	// (corroborated/legacy memories read as fully confident), or pinned is
	// kept — only old, unused, low-confidence durable debris demotes.
	// The 0.75 importance bar sits above the 0.6 tier seed, so
	// default-importance memories are not immune to demotion. It reads raw
	// Importance deliberately, not EffectiveImportance: an assessed 0.9 does
	// not immunize a memory from demotion, because switching this silently
	// would widen demote immunity across a whole backfilled corpus. Moving it
	// to the assessed signal is a deliberate follow-up, not a side effect.
	if m.AccessCount > 0 || m.Importance >= store.DemoteImportanceCeiling {
		return false
	}
	if !m.UpdatedAt.Before(olderThan) {
		return false
	}
	if m.EffectiveConfidence(now) >= demoteConfidenceFloor {
		return false
	}
	return !slices.Contains(m.Tags, PinnedTag) && !slices.Contains(m.Tags, HandoffTag)
}
