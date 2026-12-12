package rest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/store"
)

func TestScoredMemoryCarriesRawScoreOnlyWhenPresent(t *testing.T) {
	m := &memory.Memory{ID: "a", Content: "x"}
	out := apiScored([]store.Scored{
		{Memory: m, Score: 0.9, RawScore: 0.61},
		{Memory: m, Score: 0.4},
	}, nil, formatPlain)
	with, _ := json.Marshal(out[0])
	without, _ := json.Marshal(out[1])
	if !strings.Contains(string(with), `"raw_score":0.61`) {
		t.Errorf("raw_score missing from %s", with)
	}
	if strings.Contains(string(without), "raw_score") {
		t.Errorf("raw_score present on a hit without a vector score: %s", without)
	}
}

func TestScoredMemoryShipsTheBudgetExcerptAndKeepsTheFullContentHash(t *testing.T) {
	m := &memory.Memory{ID: "a", Content: "the whole stored content of the memory", Summary: "short"}
	whole := apiScored([]store.Scored{{Memory: m, Score: 0.9}}, nil, formatDetailed)[0]
	cut := apiScored([]store.Scored{{Memory: m, Score: 0.9, Excerpt: "short"}}, nil, formatDetailed)[0]
	if whole.Memory.Content != m.Content || whole.Memory.ContentTruncated != nil {
		t.Fatalf("without an excerpt the content must ship whole and unmarked: %+v", whole.Memory)
	}
	if cut.Memory.Content != "short" || cut.Memory.ContentTruncated == nil || !*cut.Memory.ContentTruncated {
		t.Fatalf("excerpt not shipped as truncated content: %+v", cut.Memory)
	}
	if *cut.Memory.ContentHash != *whole.Memory.ContentHash {
		t.Fatalf("content hash changed with the excerpt: %s vs %s", *cut.Memory.ContentHash, *whole.Memory.ContentHash)
	}
}
