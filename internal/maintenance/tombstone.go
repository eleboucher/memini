package maintenance

import (
	"context"
	"errors"
	"time"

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
			if m.SupersededBy == nil {
				continue // live memory
			}
			// Age from when the row was tombstoned (valid_to), not its last content
			// update — superseding never bumps updated_at. Legacy tombstones without
			// valid_to fall back to it.
			tombstonedAt := m.UpdatedAt
			if m.ValidTo != nil {
				tombstonedAt = *m.ValidTo
			}
			if !tombstonedAt.Before(olderThan) {
				continue // tombstoned too recently to GC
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
