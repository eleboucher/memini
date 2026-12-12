package maintenance_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// boundedListStore records every List call that would load a whole namespace:
// no limit and no narrowing filter.
type boundedListStore struct {
	store.Store
	unbounded []string
}

func (b *boundedListStore) List(ctx context.Context, ns string, f store.Filter, limit int) ([]*memory.Memory, error) {
	if limit <= 0 && len(f.Tags) == 0 {
		b.unbounded = append(b.unbounded, ns)
	}
	return b.Store.List(ctx, ns, f, limit)
}

// TestSweeperJobsDoNotLoadWholeNamespaces pins that the periodic and on-demand
// maintenance jobs read through narrow store queries or bounded pages. Each
// job runs against a namespace larger than one page so paging is exercised.
func TestSweeperJobsDoNotLoadWholeNamespaces(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	old := now.Add(-60 * 24 * time.Hour)

	seed := func(t *testing.T) *boundedListStore {
		t.Helper()
		st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "m.db"), 4)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		conf := 0.1
		head := "m0000"
		for i := range 620 {
			m := &memory.Memory{
				ID: fmt.Sprintf("m%04d", i), Namespace: "ns", Tier: memory.TierSemantic,
				Content: fmt.Sprintf("fact number %d", i/2), Importance: 0.5, Confidence: &conf,
				Tags:      []string{"import:test"},
				Metadata:  map[string]any{"import_source_namespace": "alice"},
				CreatedAt: old, UpdatedAt: old, LastAccessedAt: old,
				Embedding: []float32{1, 0, 0, 0},
			}
			if i >= 600 {
				m.SupersededBy, m.ValidTo = &head, &old
			}
			if err := st.Upsert(ctx, m); err != nil {
				t.Fatalf("upsert: %v", err)
			}
		}
		return &boundedListStore{Store: st}
	}

	for name, run := range map[string]func(st store.Store) error{
		"PurgeTombstones": func(st store.Store) error {
			n, err := maintenance.PurgeTombstones(ctx, st, now.Add(-24*time.Hour))
			if err == nil && n != 20 {
				err = fmt.Errorf("purged %d tombstones, want 20", n)
			}
			return err
		},
		"DemoteStale": func(st store.Store) error {
			n, err := maintenance.DemoteStale(ctx, st, now.Add(-24*time.Hour), now, nil)
			if err == nil && n != 600 {
				err = fmt.Errorf("demoted %d, want 600", n)
			}
			return err
		},
		"EnforceShortTermCapUnderCap": func(st store.Store) error {
			n, err := maintenance.EnforceShortTermCap(ctx, st, 1000, now)
			if err == nil && n != 0 {
				err = fmt.Errorf("evicted %d, want 0", n)
			}
			return err
		},
		"Fsck": func(st store.Store) error {
			rep, err := maintenance.Fsck(ctx, st, 0, now)
			if err == nil && len(rep.DuplicateGroups) != 300 {
				err = fmt.Errorf("found %d duplicate groups, want 300", len(rep.DuplicateGroups))
			}
			return err
		},
		"Scrub": func(st store.Store) error {
			rep, err := maintenance.Scrub(ctx, st, true)
			if err == nil && rep.ExactDuplicates != 300 {
				err = fmt.Errorf("scrubbed %d duplicates, want 300", rep.ExactDuplicates)
			}
			return err
		},
		"RepairSupersession": func(st store.Store) error {
			rep, err := maintenance.RepairSupersession(ctx, st, nil, false, nil)
			if err == nil && rep.Restored != 0 {
				err = fmt.Errorf("restored %d, want 0", rep.Restored)
			}
			return err
		},
		"ForgetByTag": func(st store.Store) error {
			n, err := maintenance.ForgetByTag(ctx, st, "ns", "import:test")
			if err == nil && n != 620 {
				err = fmt.Errorf("forgot %d, want 620", n)
			}
			return err
		},
		"MoveDryRun": func(st store.Store) error {
			rep, err := maintenance.Move(ctx, st, "ns", "elsewhere", true)
			if err == nil && rep.Moved != 620 {
				err = fmt.Errorf("dry-run move reports %d, want 620", rep.Moved)
			}
			return err
		},
		"Split": func(st store.Store) error {
			rep, err := maintenance.Split(ctx, st, "ns", nil, false)
			if err == nil && rep.Targets["alice"] != 620 {
				err = fmt.Errorf("split report %+v, want 620 moved to alice", rep)
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := seed(t)
			if err := run(st); err != nil {
				t.Fatal(err)
			}
			if len(st.unbounded) > 0 {
				t.Errorf("loaded whole namespaces %v with an unbounded List", st.unbounded)
			}
		})
	}
}
