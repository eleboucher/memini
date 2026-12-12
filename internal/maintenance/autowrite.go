package maintenance

import (
	"slices"

	"github.com/eleboucher/memini/internal/memory"
)

// AutomaticImportanceCap is the highest importance an automatic write may
// carry: just below the 0.75 bar that exempts a memory from staleness
// demotion (DemoteStale) and reserves it a reranker-pool slot.
const AutomaticImportanceCap = 0.74

// elevatedImportance is the importance at and above which a stored memory
// counts as deliberately elevated; the same bar DemoteStale applies.
const elevatedImportance = 0.75

// LimitAutomaticWrite returns tags without PinnedTag and HandoffTag (exact match,
// in a new slice, order kept) and importance lowered to AutomaticImportanceCap
// when it is higher. It changes nothing else.
//
// An automatic write (a captured turn, a hook digest, a derived fact or an
// import from another system) is content nobody chose to keep, so it may not
// arrive pinned, as a handoff, or marked as unusually important.
func LimitAutomaticWrite(tags []string, importance float64) ([]string, float64) {
	var kept []string
	for _, t := range tags {
		if t != PinnedTag && t != HandoffTag {
			kept = append(kept, t)
		}
	}
	return kept, min(importance, AutomaticImportanceCap)
}

// KeepElevation returns what an automatic write over an existing row stores:
// tags, plus PinnedTag and HandoffTag (appended in that order) when the stored
// row has them and tags does not; and the stored importance when it is at or
// above 0.75, otherwise importance unchanged. tags is not mutated. A nil
// existing returns the inputs.
//
// An upsert replaces tags wholesale, so without this a hook re-sending its
// digest under the same id would drop a pin a person added with an update.
func KeepElevation(tags []string, importance float64, existing *memory.Memory) ([]string, float64) {
	if existing == nil {
		return tags, importance
	}
	out := tags
	for _, t := range []string{PinnedTag, HandoffTag} {
		if slices.Contains(existing.Tags, t) && !slices.Contains(out, t) {
			out = append(slices.Clone(out), t)
		}
	}
	if existing.Importance >= elevatedImportance {
		importance = existing.Importance
	}
	return out, importance
}
