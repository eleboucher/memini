package maintenance

import (
	"context"
	"time"

	"github.com/eleboucher/memini/internal/store"
)

// PruneRevisions trims memory revision history to an age window and a
// per-memory cap. A maxAge of 0 prunes nothing by age (and the age bound never
// takes a memory's newest revision); a maxPerMemory of 0 applies no cap.
// Returns the number of revisions deleted, and 0 against a driver with no
// revision history.
func PruneRevisions(ctx context.Context, st store.Store, now time.Time, maxAge time.Duration, maxPerMemory int) (int64, error) {
	rs, ok := st.(store.RevisionStore)
	if !ok {
		return 0, nil
	}
	var olderThan time.Time
	if maxAge > 0 {
		olderThan = now.Add(-maxAge)
	}
	if olderThan.IsZero() && maxPerMemory <= 0 {
		return 0, nil
	}
	return rs.PruneRevisions(ctx, olderThan, maxPerMemory)
}
