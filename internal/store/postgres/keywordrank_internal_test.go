package postgres

import (
	"fmt"
	"testing"
)

// The keyword ranking call a store builds. bm25 has none: it is a query of its
// own (bm25Query), and the default.
func TestKeywordRankExpression(t *testing.T) {
	s := &Store{keywordRank: "set"}
	if err := WithKeywordRank(KeywordRankBM25, 0)(s); err != nil || s.keywordRank != "" {
		t.Fatalf("WithKeywordRank(bm25) = %q, %v, want an empty rank call", s.keywordRank, err)
	}
	for _, tc := range []struct {
		fn   string
		norm int
		want string
	}{
		{KeywordRankTSRank, 0, "ts_rank(fts, (SELECT to_tsquery('english', $1)))"},
		{KeywordRankTSRank, 1, "ts_rank(fts, (SELECT to_tsquery('english', $1)), 1)"},
		{KeywordRankTSRankCD, 0, "ts_rank_cd(fts, (SELECT to_tsquery('english', $1)))"},
		{KeywordRankTSRankCD, 4 | 32, "ts_rank_cd(fts, (SELECT to_tsquery('english', $1)), 36)"},
	} {
		s := &Store{}
		if err := WithKeywordRank(tc.fn, tc.norm)(s); err != nil {
			t.Fatalf("WithKeywordRank(%q, %d): %v", tc.fn, tc.norm, err)
		}
		if got := fmt.Sprintf(s.keywordRank, "$1"); got != tc.want {
			t.Errorf("WithKeywordRank(%q, %d) = %q, want %q", tc.fn, tc.norm, got, tc.want)
		}
	}
	for _, tc := range []struct {
		fn   string
		norm int
	}{
		{"tf_idf", 0},
		{KeywordRankBM25, 1},
		{KeywordRankTSRank, 4},
		{KeywordRankTSRankCD, 64},
		{KeywordRankTSRankCD, -1},
	} {
		if err := WithKeywordRank(tc.fn, tc.norm)(&Store{}); err == nil {
			t.Errorf("WithKeywordRank(%q, %d) accepted", tc.fn, tc.norm)
		}
	}
}
