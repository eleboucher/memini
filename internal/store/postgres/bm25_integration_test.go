//go:build integration

package postgres_test

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/postgres"
)

// TestKeywordBM25 covers what the default keyword ranking adds to matching any
// query word: weights by rarity, counted per namespace, and the switch to a
// cheaper ranking for words that match 1,000 memories or more.
func TestKeywordBM25(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDSN(t, "memini_test_bm25")
	st, err := postgres.Open(ctx, dsn, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	// fill inserts n rows with the same content, ids prefix0001 onwards.
	fill := func(ns, prefix, content string, tier memory.Tier, n int) {
		t.Helper()
		if _, err := conn.Exec(ctx, `
			INSERT INTO memories (id, namespace, tier, content, created_at, updated_at, last_accessed_at)
			SELECT $2 || to_char(i, 'FM0000'), $1, $4, $3, now(), now(), now() FROM generate_series(1, $5::int) i`,
			ns, prefix, content, string(tier), n); err != nil {
			t.Fatalf("fill %s: %v", ns, err)
		}
	}
	search := func(ns, query string, f store.Filter, k int) []store.Scored {
		t.Helper()
		got, err := st.KeywordSearch(ctx, ns, query, f, k)
		if err != nil {
			t.Fatalf("keyword search %q: %v", query, err)
		}
		if !slices.IsSortedFunc(got, func(a, b store.Scored) int {
			return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Memory.ID, b.Memory.ID))
		}) {
			t.Errorf("%q: hits are not ordered by score, then id", query)
		}
		return got
	}
	ids := func(hits []store.Scored) []string {
		out := make([]string, len(hits))
		for i, h := range hits {
			out[i] = h.Memory.ID
		}
		return out
	}

	t.Run("a rare word outranks a repeated common one", func(t *testing.T) {
		fill("rare", "common", "deploy deploy deploy", memory.TierSemantic, 20)
		fill("rare", "rare", "zanzibar", memory.TierSemantic, 1)
		if got := ids(search("rare", "deploy zanzibar", store.Filter{}, 3)); got[0] != "rare0001" {
			t.Errorf("got %v, want rare0001 first", got)
		}
	})

	t.Run("rarity is counted within the namespace", func(t *testing.T) {
		fill("mine", "alpha", "alpha", memory.TierSemantic, 1)
		fill("mine", "beta", "beta", memory.TierSemantic, 5)
		before := search("mine", "alpha beta", store.Filter{}, 10)
		fill("theirs", "x", "alpha", memory.TierSemantic, 50)
		after := search("mine", "alpha beta", store.Filter{}, 10)
		if before[0].Memory.ID != "alpha0001" || !slices.Equal(ids(before), ids(after)) || before[0].Score != after[0].Score {
			t.Errorf("another namespace changed the ranking: %v (%v) to %v (%v)",
				ids(before), before[0].Score, ids(after), after[0].Score)
		}
	})

	fill("big", "c", "release notes", memory.TierSemantic, 1100)
	fill("big", "d", "release notes", memory.TierEpisodic, 1100)
	fill("big", "z", "zanzibar", memory.TierSemantic, 2)

	t.Run("a query of only common words still ranks", func(t *testing.T) {
		fill("big", "a", "release", memory.TierWorking, 1)
		if got, want := ids(search("big", "release notes", store.Filter{}, 3)), []string{"c0001", "c0002", "c0003"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("common words fill up what rare ones leave", func(t *testing.T) {
		got := ids(search("big", "release zanzibar", store.Filter{}, 5))
		if want := []string{"z0001", "z0002", "a0001", "c0001", "c0002"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("filters apply to every part", func(t *testing.T) {
		f := store.Filter{Tiers: []memory.Tier{memory.TierEpisodic}, ExcludeIDs: []string{"d0001"}}
		got := ids(search("big", "release zanzibar", f, 3))
		if want := []string{"d0002", "d0003", "d0004"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		past := time.Now().Add(-time.Hour)
		if _, err := conn.Exec(ctx, `UPDATE memories SET expires_at = $1 WHERE id LIKE 'z%'`, past); err != nil {
			t.Fatal(err)
		}
		if got := search("big", "zanzibar", store.Filter{}, 3); len(got) != 0 {
			t.Errorf("expired memories returned: %v", ids(got))
		}
	})

	t.Run("no usable match", func(t *testing.T) {
		for _, q := range []string{"the and of", "nosuchword", ""} {
			if got := search("big", q, store.Filter{}, 3); len(got) != 0 {
				t.Errorf("%q: got %v, want nothing", q, ids(got))
			}
		}
		if got := search("empty", "release", store.Filter{}, 3); len(got) != 0 {
			t.Errorf("empty namespace returned %v", ids(got))
		}
	})

	t.Run("scores share one scale across namespaces", func(t *testing.T) {
		for _, ns := range []string{"mine", "theirs"} {
			got := search(ns, "alpha", store.Filter{}, 1)
			if s := fmt.Sprintf("%.3f", got[0].Score); s != "1.000" {
				t.Errorf("%s: a memory holding the whole query once scored %s, want 1.000", ns, s)
			}
		}
	})
}
