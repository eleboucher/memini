package memory

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAuthorshipValidRank(t *testing.T) {
	for _, tc := range []struct {
		a     Authorship
		valid bool
		rank  int
	}{
		{AuthorshipAgent, true, 3},
		{AuthorshipImported, true, 2},
		{AuthorshipCaptured, true, 1},
		{"", true, 0},
		{"bogus", false, 0},
	} {
		if tc.a.Valid() != tc.valid || tc.a.Rank() != tc.rank {
			t.Errorf("%q: Valid=%v Rank=%d, want %v %d", tc.a, tc.a.Valid(), tc.a.Rank(), tc.valid, tc.rank)
		}
	}
}

func TestLeastTrusted(t *testing.T) {
	for _, tc := range []struct{ a, b, want Authorship }{
		{AuthorshipAgent, AuthorshipCaptured, AuthorshipCaptured},
		{AuthorshipImported, AuthorshipAgent, AuthorshipImported},
		{AuthorshipCaptured, AuthorshipImported, AuthorshipCaptured},
		{AuthorshipAgent, AuthorshipAgent, AuthorshipAgent},
		{"", AuthorshipCaptured, AuthorshipCaptured},
		{AuthorshipAgent, "", AuthorshipAgent},
		{"", "", ""},
	} {
		if got := LeastTrusted(tc.a, tc.b); got != tc.want {
			t.Errorf("LeastTrusted(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestEffectiveAuthorship(t *testing.T) {
	if got := (&Memory{}).EffectiveAuthorship(); got != AuthorshipAgent {
		t.Errorf("empty = %q, want agent", got)
	}
	if got := (&Memory{Authorship: AuthorshipCaptured}).EffectiveAuthorship(); got != AuthorshipCaptured {
		t.Errorf("stored = %q, want captured", got)
	}
}

func TestValidationHash(t *testing.T) {
	// sha256("hello world" + 0x00 + "A Summary"): content is normalised, summary is not.
	const want = "2c3d7feaee974865852758988bc615147824d5f7cea328fd5ed87a52845076a0"
	if got := ValidationHash("  Hello   WORLD ", "A Summary"); got != want {
		t.Errorf("hash = %s, want %s", got, want)
	}
	// sha256("hello world" + 0x00)
	if got := ValidationHash("hello world", ""); got != "430646847e70344c09f58739e99d5bc96eac8d5fe7295cf196b986279876bf9b" {
		t.Errorf("empty-summary hash = %s", got)
	}
	if ValidationHash("hello world", "a summary") == want {
		t.Error("summary case must change the hash")
	}
}

func TestCitationJSON(t *testing.T) {
	b, err := json.Marshal(Citation{Path: "a/b.go"})
	if err != nil || string(b) != `{"path":"a/b.go"}` {
		t.Fatalf("minimal citation = %s, %v", b, err)
	}
	b, _ = json.Marshal(Citation{Path: "a/b.go", LineStart: 3, LineEnd: 9, Symbol: "F", Quote: "func F()"})
	if string(b) != `{"path":"a/b.go","line_start":3,"line_end":9,"symbol":"F","quote":"func F()"}` {
		t.Fatalf("full citation = %s", b)
	}
}

func TestMemoryJSONNeverCarriesValidatedHash(t *testing.T) {
	b, err := json.Marshal(Memory{ID: "x", ValidatedHash: "abc123", Validation: ValidationConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "validated_hash") || strings.Contains(string(b), "abc123") {
		t.Errorf("Memory JSON carries the validated hash: %s", b)
	}
}

func TestMemoryJSONOmitsEmptyProvenance(t *testing.T) {
	b, _ := json.Marshal(Memory{ID: "x"})
	for _, k := range []string{"authorship", "citations", "validated_at", "validated_hash", `"validation"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("zero Memory JSON contains %s: %s", k, b)
		}
	}
}
