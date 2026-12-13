package maintenance

import (
	"context"
	"errors"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// PurgeTombstones hard-deletes superseded (tombstoned) memories last updated
// before olderThan, reclaiming the storage and vector-index space they occupy.
// Tombstones are already excluded from default recall, so this never changes
// those results; it only frees space and bounds how far back time-travel (as_of)
// recall can reach. Returns the count deleted.
func PurgeTombstones(ctx context.Context, st store.Store, olderThan time.Time) (int, error) {
	total := 0
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		// The store returns only tombstones aged past olderThan; the checks
		// below stay as the exact rule.
		mems, err := st.ListTombstoned(ctx, olderThan, after, pageSize)
		if err != nil {
			return total, err
		}
		if len(mems) == 0 {
			return total, nil
		}
		after = mems[len(mems)-1].ID
		for _, m := range mems {
			if !purgeableTombstone(m, olderThan) {
				continue
			}
			// A tombstone restored since the page was read is live again:
			// decide on the current row, never on the listed copy.
			cur, err := recheck(ctx, st, m.Namespace, m.ID)
			if err != nil {
				return total, err
			}
			if cur == nil || !purgeableTombstone(cur, olderThan) {
				continue
			}
			if err := st.Delete(ctx, m.Namespace, m.ID); err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					return total, err
				}
				continue
			}
			total++
		}
	}
}

// purgeableTombstone reports whether m is a tombstone old enough to GC.
func purgeableTombstone(m *memory.Memory, olderThan time.Time) bool {
	if m.SupersededBy == nil {
		return false // live memory
	}
	// Age from when the row was tombstoned (valid_to), not its last content
	// update — superseding never bumps updated_at. Legacy tombstones without
	// valid_to fall back to it.
	tombstonedAt := m.UpdatedAt
	if m.ValidTo != nil {
		tombstonedAt = *m.ValidTo
	}
	return tombstonedAt.Before(olderThan) // else tombstoned too recently to GC
}
