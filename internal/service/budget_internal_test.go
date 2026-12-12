package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/api/render"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func budgetHit(id string, words int, summary, chunk string) store.Scored {
	parts := make([]string, words)
	for i := range parts {
		parts[i] = fmt.Sprintf("w%d", i)
	}
	return store.Scored{
		Memory:       &memory.Memory{ID: id, Content: strings.Join(parts, " "), Summary: summary},
		MatchedChunk: chunk,
	}
}

func budgetIDs(res []store.Scored) string {
	ids := make([]string, len(res))
	for i, r := range res {
		ids[i] = r.Memory.ID
		if r.Excerpt != "" {
			ids[i] += "*"
		}
	}
	return strings.Join(ids, " ")
}

// A 30-word item costs 50 tokens, a 200-word one 277, a 3-word summary 14, a
// 5-word item 17 (render.ApproxTokens + 10 per item).
func budgetFixture() []store.Scored {
	return []store.Scored{
		budgetHit("short", 30, "", ""),
		budgetHit("summarised", 200, "tiny summary here", ""),
		budgetHit("long", 200, "", ""),
		budgetHit("chunked", 200, "", "the matched passage"),
		budgetHit("tail", 5, "", ""),
	}
}

func TestRecallBudgetDefaultStopsAtTheFirstOverflow(t *testing.T) {
	var omitted int
	in := RecallInput{MaxTokens: 100, Omitted: &omitted}
	got, n := (&Service{}).applyRecallBudget(in, budgetFixture())
	if budgetIDs(got) != "short" || n != 4 || omitted != 4 {
		t.Fatalf("got [%s], omitted %d/%d; want [short] and 4: the default budget stops at the first item that overflows",
			budgetIDs(got), n, omitted)
	}
}

func TestRecallBudgetPackingSubstitutesThenSkips(t *testing.T) {
	var omitted int
	in := RecallInput{MaxTokens: 100, Omitted: &omitted}
	got, n := (&Service{budgetPacking: true}).applyRecallBudget(in, budgetFixture())
	// short 50; summarised ships as its summary (14, total 64); long has no
	// summary and its 240-rune cut does not fit, so it is skipped; chunked
	// ships as its matched chunk (14, total 78); tail fits whole (17, total 95).
	if budgetIDs(got) != "short summarised* chunked* tail" || n != 1 || omitted != 1 {
		t.Fatalf("got [%s], omitted %d/%d; want [short summarised* chunked* tail] and 1", budgetIDs(got), n, omitted)
	}
	if got[1].Excerpt != "tiny summary here" || got[2].Excerpt != "the matched passage" {
		t.Fatalf("excerpts %q and %q", got[1].Excerpt, got[2].Excerpt)
	}
	if got[1].Memory.Content == got[1].Excerpt {
		t.Fatal("the memory's own content must stay whole; only the excerpt is short")
	}
	used := 0
	for _, r := range got {
		text := r.Memory.Content
		if r.Excerpt != "" {
			text = r.Excerpt
		}
		used += render.ApproxTokens(text) + render.ItemOverheadTokens
	}
	if used > in.MaxTokens {
		t.Fatalf("shipped %d tokens over a budget of %d", used, in.MaxTokens)
	}
}

// With the concise projection already priced, the summary is not a shorter
// form; only the matched chunk is left to try.
func TestRecallBudgetPackingWithConciseEstimate(t *testing.T) {
	in := RecallInput{MaxTokens: 40, EstimateConcise: true}
	got, _ := (&Service{budgetPacking: true}).applyRecallBudget(in, budgetFixture()[1:])
	// summarised 14 (its summary, priced as usual, no excerpt); long's cut does
	// not fit; chunked ships its chunk (14, total 28); tail 17 would make 45.
	if budgetIDs(got) != "summarised chunked*" {
		t.Fatalf("got [%s], want [summarised chunked*]", budgetIDs(got))
	}
}

func TestRecallBudgetPackingNeverReturnsNothing(t *testing.T) {
	got, n := (&Service{budgetPacking: true}).applyRecallBudget(RecallInput{MaxTokens: 1}, budgetFixture()[1:])
	if budgetIDs(got) != "summarised*" || n != 3 || got[0].Excerpt != "tiny summary here" {
		t.Fatalf("got [%s], omitted %d; want the top result alone in its shortest form", budgetIDs(got), n)
	}
	// No budget: nothing is touched.
	got, n = (&Service{budgetPacking: true}).applyRecallBudget(RecallInput{}, budgetFixture())
	if budgetIDs(got) != "short summarised long chunked tail" || n != 0 {
		t.Fatalf("unbounded: got [%s], omitted %d", budgetIDs(got), n)
	}
}
