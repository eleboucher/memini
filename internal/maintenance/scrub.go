package maintenance

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// ScrubReport summarizes a content-quality scrub. Counts are the number of
// memories that were (or, in a preview, would be) deleted in each category.
type ScrubReport struct {
	LifecycleNoise  int `json:"lifecycle_noise"`
	ExactDuplicates int `json:"exact_duplicates"`
	Namespaces      int `json:"namespaces"`
}

// Total returns the number of memories removed across all categories.
func (r ScrubReport) Total() int { return r.LifecycleNoise + r.ExactDuplicates }

// lifecycleNoisePrefixes are the session-lifecycle markers some plugins write to
// the store as episodic memories. They record that a session stopped, not any
// fact worth recalling, so a scrub removes them. Matched case-insensitively on
// the normalized (whitespace-collapsed, lowercased) content.
var lifecycleNoisePrefixes = []string{
	"session ended in ",
	"stop checkpoint in ",
}

// isLifecycleNoise reports whether content is a session-lifecycle marker rather
// than a real memory. normalized must be memory.NormalizeContent(content).
func isLifecycleNoise(normalized string) bool {
	for _, p := range lifecycleNoisePrefixes {
		if strings.HasPrefix(normalized, p) {
			return true
		}
	}
	return false
}

// Scrub removes content-level junk that the namespace-oriented doctor fix and
// the embedding-similarity dedup pass both miss: session-lifecycle markers
// ("Session ended", "Stop checkpoint") and exact-duplicate memories (identical
// normalized content within a namespace, keeping the oldest). It previews when
// apply is false, returning the counts that would be removed without mutating
// the store. Live memories only — tombstones are left alone (already excluded
// from recall and reversible). Returns the per-category report.
func Scrub(ctx context.Context, st store.Store, apply bool) (ScrubReport, error) {
	var rep ScrubReport
	namespaces, err := st.ListNamespaces(ctx)
	if err != nil {
		return rep, err
	}
	rep.Namespaces = len(namespaces)

	del := func(ns, id string) error {
		if !apply {
			return nil
		}
		if err := st.Delete(ctx, ns, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	}

	for _, ns := range namespaces {
		// Key on (tier, normalized content), matching the per-tier write-time
		// dedup: identical content may legitimately coexist across tiers (a
		// promoted semantic fact and its episodic source), and a namespace-wide
		// key would irreversibly delete those. The key is a digest and the
		// value only the current survivor, so the pass never holds the
		// namespace's text.
		//
		// The survivor of each group is its oldest member (created_at, then
		// ID), so the result is deterministic. Pages arrive in ID order, not
		// age order, so a later, older row displaces the survivor seen so far.
		keep := map[[sha256.Size]byte]scrubSurvivor{}
		err := eachPage(ctx, st, ns, store.Filter{}, func(page []*memory.Memory) error {
			for _, m := range page {
				norm := memory.NormalizeContent(m.Content)
				if isLifecycleNoise(norm) {
					if err := del(ns, m.ID); err != nil {
						return err
					}
					rep.LifecycleNoise++
					continue
				}
				key := sha256.Sum256([]byte(string(m.Tier) + "\x00" + norm))
				cur := scrubSurvivor{id: m.ID, createdAt: m.CreatedAt}
				prev, dup := keep[key]
				if !dup {
					keep[key] = cur
					continue
				}
				drop := cur
				if cur.olderThan(prev) {
					keep[key], drop = cur, prev
				}
				if err := del(ns, drop.id); err != nil {
					return err
				}
				rep.ExactDuplicates++
			}
			return nil
		})
		if err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// scrubSurvivor is the member of a duplicate group a scrub keeps so far.
type scrubSurvivor struct {
	id        string
	createdAt time.Time
}

func (a scrubSurvivor) olderThan(b scrubSurvivor) bool {
	if !a.createdAt.Equal(b.createdAt) {
		return a.createdAt.Before(b.createdAt)
	}
	return a.id < b.id
}
