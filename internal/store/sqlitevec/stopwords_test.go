package sqlitevec_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// keywordHits stores two memories and returns the IDs a keyword search for
// query finds, with the store opened with opts.
func keywordHits(t *testing.T, query string, opts ...sqlitevec.Option) []string {
	t.Helper()
	ctx := context.Background()
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "stop.db"), 4, opts...)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Unix(1_700_000_000, 0).UTC()
	for id, content := range map[string]string{
		"policy": "log retention policy: ninety days",
		"filler": "what the team is doing for the offsite",
	} {
		if err := st.Upsert(ctx, &memory.Memory{
			ID: id, Namespace: "ns", Content: content, Tier: memory.TierSemantic,
			Embedding: []float32{1, 0, 0, 0}, CreatedAt: now, UpdatedAt: now, LastAccessedAt: now,
		}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}
	res, err := st.KeywordSearch(ctx, "ns", query, store.Filter{Now: now}, 10)
	if err != nil {
		t.Fatalf("keyword search: %v", err)
	}
	ids := make([]string, len(res))
	for i, r := range res {
		ids[i] = r.Memory.ID
	}
	return ids
}

func TestKeywordSearchStopwords(t *testing.T) {
	const query = "what is the retention policy"

	// Default: every word is searched, so the memory sharing only "what",
	// "the" and "is" matches too.
	if got := keywordHits(t, query); len(got) != 2 {
		t.Errorf("default store: got %v, want both memories", got)
	}
	if got := keywordHits(t, query, sqlitevec.WithStopwordFilter()); len(got) != 1 || got[0] != "policy" {
		t.Errorf("stopword filter: got %v, want only the policy memory", got)
	}
	// A query of nothing but stopwords still searches.
	if got := keywordHits(t, "what is the", sqlitevec.WithStopwordFilter()); len(got) != 1 || got[0] != "filler" {
		t.Errorf("stopword-only query: got %v, want the filler memory", got)
	}
}
