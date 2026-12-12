package maintenance

import (
	"context"
	"errors"
	"slices"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// ForgetByTag deletes every memory in a namespace carrying tag, including
// superseded and expired ones, and returns the count deleted. With the import
// provenance tag (import:<source>:<date>) this undoes a single bulk import.
func ForgetByTag(ctx context.Context, st store.Store, namespace, tag string) (int64, error) {
	var deleted int64
	f := store.Filter{Tags: []string{tag}, IncludeSuperseded: true, IncludeExpired: true}
	err := eachPage(ctx, st, namespace, f, func(page []*memory.Memory) error {
		for _, m := range page {
			if !slices.Contains(m.Tags, tag) {
				continue
			}
			if err := st.Delete(ctx, namespace, m.ID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue // raced with another delete
				}
				return err
			}
			deleted++
		}
		return nil
	})
	return deleted, err
}
