package sqlitevec

import (
	"testing"
)

func TestFtsQuery(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"the quick fox", `"quick" OR "fox"`},    // stopwords dropped
		{"what is it", `"what" OR "is" OR "it"`}, // unless there is nothing else
		{"single", `"single"`},
		{"Deploy the deploy, the DEPLOY log", `"deploy" OR "log"`}, // repeats dropped
		{"", ""},
		{"a", ""}, // no usable terms
		// FTS5 metacharacters and operators are neutralized by construction:
		// every term is letters, digits and marks only, and quoted, so user input
		// can never inject MATCH syntax.
		{`NEAR(foo bar)`, `"near" OR "foo" OR "bar"`},
		{`"quoted phrase"`, `"quoted" OR "phrase"`},
		{`col:value AND x*`, `"col" OR "value"`},
		{"東京タワー", `"東京タワー"`},
	}
	for _, tt := range tests {
		if got := ftsQuery(tt.in); got != tt.want {
			t.Errorf("ftsQuery(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
