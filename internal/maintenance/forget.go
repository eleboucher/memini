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
	return ForgetByTagWhere(ctx, st, namespace, tag, nil)
}

// ForgetByTagWhere is ForgetByTag limited to the memories allow accepts; a nil
// allow accepts every one.
func ForgetByTagWhere(ctx context.Context, st store.Store, namespace, tag string,
	allow func(*memory.Memory) bool,
) (int64, error) {
	var deleted int64
	f := store.Filter{Tags: []string{tag}, IncludeSuperseded: true, IncludeExpired: true}
	err := eachPage(ctx, st, namespace, f, func(page []*memory.Memory) error {
		for _, m := range page {
			if !slices.Contains(m.Tags, tag) || (allow != nil && !allow(m)) {
				continue
			}
			// A row retagged or moved since the page was read is kept: decide
			// on the current row.
			cur, err := recheck(ctx, st, namespace, m.ID)
			if err != nil {
				return err
			}
			if cur == nil || !slices.Contains(cur.Tags, tag) || (allow != nil && !allow(cur)) {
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
