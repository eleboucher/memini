package maintenance

import (
	"context"
	"errors"
	"log/slog"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

// RepairReport summarizes one supersession-repair pass.
type RepairReport struct {
	Restored   int  `json:"restored"`
	Namespaces int  `json:"namespaces"`
	DryRun     bool `json:"dry_run"`
}

// RepairSupersession restores memories stranded by a broken supersession chain:
// a tombstoned row whose superseded_by chain never reaches a live memory (its
// representative was itself superseded, or deleted) is cleared back to live, so
// every cluster keeps a recallable head. A genuine duplicate is re-collapsed by
// the next dedup pass. Empty namespaces means every namespace; a per-namespace
// error is logged and skipped so one bad namespace can't abort the rest.
func RepairSupersession(ctx context.Context, st store.Store, namespaces []string, dryRun bool, log *slog.Logger) (RepairReport, error) {
	rep := RepairReport{DryRun: dryRun}
	if log == nil {
		log = slog.Default()
	}
	if len(namespaces) == 0 {
		var err error
		if namespaces, err = st.ListNamespaces(ctx); err != nil {
			return rep, err
		}
	}
	for _, ns := range namespaces {
		n, err := repairNamespace(ctx, st, ns, dryRun)
		if err != nil {
			log.Warn("supersession repair failed", "namespace", ns, "error", err)
			continue
		}
		if n > 0 {
			rep.Namespaces++
			rep.Restored += n
		}
	}
	return rep, nil
}

func repairNamespace(ctx context.Context, st store.Store, ns string, dryRun bool) (int, error) {
	// The chain walk needs every row's successor but nothing else, so keep
	// only id -> superseded_by ("" for a live row) rather than the memories.
	next := map[string]string{}
	var tombstones []string
	err := eachPage(ctx, st, ns, store.Filter{IncludeSuperseded: true, IncludeExpired: true},
		func(page []*memory.Memory) error {
			for _, m := range page {
				if m.SupersededBy == nil {
					next[m.ID] = ""
					continue
				}
				next[m.ID] = *m.SupersededBy
				tombstones = append(tombstones, m.ID)
			}
			return nil
		})
	if err != nil {
		return 0, err
	}
	var restored int
	for _, id := range tombstones {
		if reachesLive(id, next) {
			continue
		}
		restored++
		if dryRun {
			continue
		}
		if err := st.Restore(ctx, ns, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			return restored, err
		}
	}
	return restored, nil
}

// reachesLive reports whether id's superseded_by chain ends at a live row
// (one whose next entry is ""). A missing target or a cycle returns false: the
// cluster has no recallable head.
func reachesLive(id string, next map[string]string) bool {
	seen := map[string]bool{}
	for {
		succ, ok := next[id]
		if !ok {
			return false
		}
		if succ == "" {
			return true
		}
		if seen[id] {
			return false
		}
		seen[id] = true
		id = succ
	}
}
