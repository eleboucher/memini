package service_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/service/recalltest"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// runFixedWith seeds a fresh fixed corpus and runs its queries under opts. A
// fresh store per run matters: recall reinforces what it returns, so a second
// run on the same store would rank differently for that reason alone.
func runFixedWith(t *testing.T, opts ...service.Option) map[string]string {
	t.Helper()
	st, err := sqlitevec.Open(t.Context(), filepath.Join(t.TempDir(), "x.db"), recalltest.Dims)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	recalltest.SeedFixed(t, st)
	return recalltest.RunFixed(t, recalltest.NewService(st, opts...))
}

func sortedIDs(s string) string {
	ids := strings.Fields(s)
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

func TestMMROffLeavesFixedCorpusUnchanged(t *testing.T) {
	base := runFixedWith(t)
	off := runFixedWith(t, service.WithMMR(0))
	for _, q := range recalltest.FixedQueries {
		if off[q.Name] != base[q.Name] {
			t.Errorf("%s: got %q, want %q", q.Name, off[q.Name], base[q.Name])
		}
	}
}

func TestMMROnReordersWithoutChangingMembership(t *testing.T) {
	base := runFixedWith(t)
	on := runFixedWith(t, service.WithMMR(0.3))
	changed := false
	for _, q := range recalltest.FixedQueries {
		if sortedIDs(on[q.Name]) != sortedIDs(base[q.Name]) {
			t.Errorf("%s: membership changed: got %q, want the ids of %q", q.Name, on[q.Name], base[q.Name])
		}
		if first := strings.Fields(base[q.Name]); len(first) > 0 && !strings.HasPrefix(on[q.Name], first[0]) {
			t.Errorf("%s: top result moved: got %q, base %q", q.Name, on[q.Name], base[q.Name])
		}
		// The corpus's vectorless rows keep their slots.
		for _, id := range []string{"m08", "m13", "m19"} {
			if b, o := slices.Index(strings.Fields(base[q.Name]), id), slices.Index(strings.Fields(on[q.Name]), id); b != o {
				t.Errorf("%s: vectorless %s moved from %d to %d", q.Name, id, b, o)
			}
		}
		changed = changed || on[q.Name] != base[q.Name]
	}
	if !changed {
		t.Fatal("MMR on reordered no query of the fixed corpus")
	}
}
