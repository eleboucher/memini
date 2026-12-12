package sqlitevec

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/store"
)

// queryPlan returns the EXPLAIN QUERY PLAN detail lines for q, joined.
func queryPlan(t *testing.T, s *Store, q string, args ...any) string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("plan rows: %v", err)
	}
	return strings.Join(lines, "\n")
}

// The repair claim runs every few seconds forever and RearmRepairs on every
// sweep, so both must read the partial idx_memories_repair index rather than
// scan the memories table.
func TestRepairQueriesUseRepairIndex(t *testing.T) {
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "plan.db"), 4)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for _, tc := range []struct {
		name string
		q    string
		args []any
	}{
		{"claim", claimRepairsSQL, []any{int64(2), "pending", int64(1), 10}},
		{"rearm", rearmRepairsSQL, []any{"pending", int64(2), "failed", int64(1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := queryPlan(t, s, tc.q, tc.args...)
			if !strings.Contains(plan, "idx_memories_repair") {
				t.Errorf("plan does not use idx_memories_repair:\n%s", plan)
			}
			if strings.Contains(plan, "SCAN memories") && !strings.Contains(plan, "SCAN memories USING INDEX idx_memories_repair") {
				t.Errorf("plan scans the memories table:\n%s", plan)
			}
		})
	}
}

// Maintenance jobs walk whole namespaces a page at a time; every page must be
// an index range read in ID order. A plan that sorts would re-read the rest of
// the namespace for each page, making a walk quadratic.
func TestListPageReadsInIndexOrder(t *testing.T) {
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "plan.db"), 4)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	where, args := filterClause(store.Filter{IncludeSuperseded: true, IncludeExpired: true})
	plan := queryPlan(t, s, listPageSQL(where), append(append([]any{"ns", ""}, args...), 500)...)
	if !strings.Contains(plan, "idx_memories_namespace_id") {
		t.Errorf("plan does not use idx_memories_namespace_id:\n%s", plan)
	}
	if strings.Contains(plan, "TEMP B-TREE") {
		t.Errorf("plan sorts instead of reading in index order:\n%s", plan)
	}
}
