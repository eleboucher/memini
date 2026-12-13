package postgres

import (
	"fmt"
	"testing"
)

// The keyword ranking call a store builds. The first row is the SQL every
// store ran before the option existed, and still runs without it.
func TestKeywordRankExpression(t *testing.T) {
	const today = "ts_rank(fts, to_tsquery('english', $1))"
	if got := fmt.Sprintf(defaultKeywordRank, "$1"); got != today {
		t.Fatalf("default keyword rank = %q, want %q", got, today)
	}
	for _, tc := range []struct {
		fn   string
		norm int
		want string
	}{
		{KeywordRankTSRank, 0, today},
		{KeywordRankTSRank, 1, "ts_rank(fts, to_tsquery('english', $1), 1)"},
		{KeywordRankTSRankCD, 0, "ts_rank_cd(fts, to_tsquery('english', $1))"},
		{KeywordRankTSRankCD, 4 | 32, "ts_rank_cd(fts, to_tsquery('english', $1), 36)"},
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
		{"bm25", 0},
		{KeywordRankTSRank, 4},
		{KeywordRankTSRankCD, 64},
		{KeywordRankTSRankCD, -1},
	} {
		if err := WithKeywordRank(tc.fn, tc.norm)(&Store{}); err == nil {
			t.Errorf("WithKeywordRank(%q, %d) accepted", tc.fn, tc.norm)
		}
	}
}
