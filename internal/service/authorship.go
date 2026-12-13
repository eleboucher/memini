package service

import (
	"maps"
	"slices"

	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
)

// isAutomatic reports whether a write is content nobody chose to save: a write
// flagged automatic by a derived-fact writer in this package, one the caller
// declares captured or imported, or one the server infers is a capture. An
// edit through Update is never automatic, so a deliberate pin on a captured row
// works.
func isAutomatic(in RememberInput) bool {
	if in.viaUpdate {
		return false
	}
	return in.automatic ||
		in.Authorship == memory.AuthorshipCaptured ||
		in.Authorship == memory.AuthorshipImported ||
		memory.InferAuthorship(in.ID, in.Metadata) == memory.AuthorshipCaptured
}

// limitAutomatic applies the automatic-write limits to what the write itself
// carries: the pinned and handoff tags are removed and importance is capped
// below 0.75. Confidence and AssessedImportance are left alone. It runs before
// validation, so a stripped handoff tag never steers the tier or the slot.
func limitAutomatic(in RememberInput) RememberInput {
	if isAutomatic(in) {
		in.Tags, in.Importance = maintenance.LimitAutomaticWrite(in.Tags, in.Importance)
	}
	return in
}

// keepElevation keeps a pin, a handoff tag and an importance of 0.75 or more
// that are already on the row an automatic write upserts over: an upsert
// replaces tags wholesale, so a hook re-sending its digest under the same id
// would otherwise drop a pin a person added. When it restores the handoff tag
// it also restores the handoff metadata the request lacks, so the row stays out
// of recall the way a handoff does. A non-automatic write is returned as is.
func keepElevation(in RememberInput, existing *memory.Memory) RememberInput {
	if existing == nil || !isAutomatic(in) {
		return in
	}
	hadHandoff := isHandoff(in.Tags)
	in.Tags, in.Importance = maintenance.KeepElevation(in.Tags, in.Importance, existing)
	if hadHandoff || !isHandoff(in.Tags) {
		return in
	}
	meta := make(map[string]any, len(in.Metadata)+3)
	maps.Copy(meta, in.Metadata)
	for _, k := range []string{metaMemoryType, MetaHandoffMarker, MetaHandoffSlot} {
		if v, ok := existing.Metadata[k]; ok {
			if _, set := meta[k]; !set {
				meta[k] = v
			}
		}
	}
	in.Metadata = meta
	return in
}

// resolveAuthorship is the one place the write path decides who wrote a
// memory. The most trust a request can carry is what the server infers from it,
// lowered by any declared value. An upsert by id lowers a row to that and never
// raises it; an Update keeps the stored value, as does an upsert carrying no
// less-trusted content (a legacy row with no stored value stays empty).
func resolveAuthorship(in RememberInput, existing *memory.Memory) memory.Authorship {
	floor := memory.InferAuthorship(in.ID, in.Metadata)
	if in.Authorship != "" {
		floor = memory.LeastTrusted(floor, in.Authorship)
	}
	switch {
	case existing == nil:
		return floor
	case !in.viaUpdate && floor.Rank() < existing.EffectiveAuthorship().Rank():
		return floor
	default:
		return existing.Authorship
	}
}

// leastTrustedOf is the authorship a fact derived from sources carries: the
// least trusted of theirs, agent for an empty slice.
func leastTrustedOf(sources []*memory.Memory) memory.Authorship {
	out := memory.AuthorshipAgent
	for _, m := range sources {
		out = memory.LeastTrusted(out, m.EffectiveAuthorship())
	}
	return out
}

// ranksBelow reports whether incoming is less trusted than target.
func ranksBelow(incoming, target *memory.Memory) bool {
	return incoming.EffectiveAuthorship().Rank() < target.EffectiveAuthorship().Rank()
}

// linkTo appends id to m.LinkedMemoryIDs unless it is already there.
func linkTo(m *memory.Memory, id string) {
	if !slices.Contains(m.LinkedMemoryIDs, id) {
		m.LinkedMemoryIDs = append(m.LinkedMemoryIDs, id)
	}
}

// dedupOutranked reports whether write-time dedup must leave existing alone:
// action is WriteDedupSupersede or WriteDedupCoalesce and ranksBelow(incoming, existing).
// Both modes tombstone or fold into the stored row, which a less trusted write
// may not do; the hint mode only suggests a merge and is not gated.
func dedupOutranked(incoming, existing *memory.Memory, action WriteDedupAction) bool {
	return (action == WriteDedupSupersede || action == WriteDedupCoalesce) && ranksBelow(incoming, existing)
}
